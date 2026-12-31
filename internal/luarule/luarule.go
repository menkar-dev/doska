// Package luarule runs a status rule written in Lua. It is the only package that knows the engine.
package luarule

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/arnodel/golua/code"
	"github.com/arnodel/golua/lib"
	"github.com/arnodel/golua/lib/base"
	"github.com/arnodel/golua/lib/mathlib"
	"github.com/arnodel/golua/lib/packagelib"
	"github.com/arnodel/golua/lib/stringlib"
	"github.com/arnodel/golua/lib/tablelib"
	"github.com/arnodel/golua/lib/utf8lib"
	rt "github.com/arnodel/golua/runtime"

	"github.com/menkar-dev/doska/internal/luaapi"
)

// MaxText is how many characters of a rule's text reach the board.
const MaxText = 500

// File is one source file of a package.
type File struct {
	Name   string
	Source []byte
}

// Limits of one call, memory as the engine counts it.
type Limits struct {
	Time   time.Duration
	Memory uint64
	Trial  bool    // not a live change: a call left behind takes no place of the live ones
	Print  *Output // what print writes to; nil: nowhere, as on a working board
	Read   Reader
}

// Verdict of a rule; an empty Kind lets the change pass.
type Verdict struct {
	Kind string // "", "warn", "refuse"
	Text string
}

var (
	ErrTime   = errors.New("time limit")
	ErrMemory = errors.New("memory limit")
	// ErrBusy: too many calls are left behind, so this one was not started
	ErrBusy = errors.New("too many calls are still running")
)

// Error is a fault of the script itself; its text is untrusted.
type Error struct{ Text string }

func (e *Error) Error() string { return e.Text }

// Program is the compiled form of a package. It is shared between calls and never changes.
type Program struct {
	units  []*code.Unit
	left   atomic.Int32 // its calls left behind
	tables []Table
	status bool
}

var compileLimits = Limits{Time: time.Second, Memory: 64 << 20}

// Compile builds the files, in the order given, and runs them once, within the limits of a call, to see that they
// register a rule.
func Compile(files []File, settings map[string]any, l Limits) (*Program, error) {
	p := &Program{}
	r, _ := newRuntime()
	err := guard(r, compileLimits, func() error {
		for _, f := range files {
			u, _, err := r.CompileLuaChunk(f.Name, f.Source)
			if err != nil {
				return err
			}
			p.units = append(p.units, u)
		}
		return nil
	})
	if errors.Is(err, ErrTime) {
		return nil, &Error{Text: "the package takes too long to compile"}
	}
	if err != nil {
		return nil, err
	}
	g, err := p.load(settings, l)
	if err != nil {
		return nil, err
	}
	p.tables, p.status = g.tables, !g.status.IsNil()
	return p, nil
}

// Run asks the rule about one change. Everything, loading included, is inside the limits.
// settings is what doska.settings holds.
func (p *Program) Run(event, settings map[string]any, l Limits) (Verdict, error) {
	if event == nil {
		event = map[string]any{}
	}
	return p.bounded("", event, settings, l)
}

// load runs the files and asks nothing.
func (p *Program) load(settings map[string]any, l Limits) (*loaded, error) {
	r, err := p.wait(l, func(read reader) (result, error) { return p.run("", nil, settings, l, read) })
	return r.loaded, err
}

func (p *Program) bounded(name string, event, settings map[string]any, l Limits) (Verdict, error) {
	r, err := p.wait(l, func(read reader) (result, error) { return p.run(name, event, settings, l, read) })
	return r.verdict, err
}

type result struct {
	verdict Verdict
	loaded  *loaded
}

// The engine looks at its clock once in 10 000 steps, and one step may compare two strings of megabytes. So the call
// has its own goroutine, left behind at the limit; the engine ends it at its next look.
const (
	maxAbandoned = 4 // of live changes, all programs together
	maxTrial     = 2 // of the editor, tests and packing
	maxOfOne     = 2 // of one program: the others keep their places
	graceTime    = 10 * time.Millisecond
)

var abandoned, abandonedTrial atomic.Int32

// wait touches nothing of the caller after it returns but Output: the goroutine only reads the program and the event. What
// the rule reads of the board is read here, on the goroutine of the write, so a call left behind never holds its transaction.
func (p *Program) wait(l Limits, run func(reader) (result, error)) (result, error) {
	all, most := &abandoned, int32(maxAbandoned)
	if l.Trial {
		all, most = &abandonedTrial, maxTrial
	}
	if all.Load() >= most || p.left.Load() >= maxOfOne {
		return result{}, ErrBusy
	}
	type end struct {
		result
		err error
	}
	done := make(chan end, 1)
	var settled atomic.Bool // by whoever comes first: the end of the call or the end of the waiting
	asks, gone, until := make(chan boardAsk), make(chan struct{}), time.Now().Add(l.Time)
	defer close(gone)
	go func() {
		v, err := run(func(name string, args []any) (any, error) { return askFor(asks, gone, name, args) })
		if !settled.CompareAndSwap(false, true) {
			all.Add(-1)
			p.left.Add(-1)
		}
		done <- end{v, err}
	}()
	timer := time.NewTimer(l.Time + graceTime)
	defer timer.Stop()
	for waiting := true; waiting; {
		select {
		case e := <-done:
			return e.result, e.err
		case a := <-asks:
			v, err := l.Read(a.name, a.args, time.Until(until))
			if err == nil && time.Now().After(until) {
				v, err = nil, ErrTime
			}
			a.got <- boardAnswer{v, err}
			if isLost(err) {
				return result{}, err // the goroutine stops at once: the reader takes the error for its last
			}
		case <-timer.C:
			waiting = false
		}
	}
	if settled.CompareAndSwap(false, true) {
		all.Add(1)
		p.left.Add(1)
		return result{}, ErrTime
	}
	e := <-done
	return e.result, e.err
}

// run with a nil event only loads the package; name is that of the check to ask, "" for the status rule.
func (p *Program) run(name string, event, settings map[string]any, l Limits, read reader) (res result, err error) {
	// this goroutine has nobody above it to catch a panic
	defer func() {
		if p := recover(); p != nil {
			res, err = result{}, &Error{Text: clean(fmt.Sprint("engine fault: ", p))}
		}
	}()
	r, env := newRuntime()
	got := newLoaded()
	verdicts := map[*rt.Table]Verdict{}
	registerAPI(r, env, settings, got, verdicts)
	reads := registerReads(r, env, got, l, read)
	files := registerGlobals(r, env, p.units, l.Print)
	err = guard(r, l, func() error {
		t := r.MainThread()
		for _, u := range p.units {
			if _, err := files.load(t, u.Source); err != nil {
				return err
			}
		}
		if err := got.check(); err != nil {
			return err
		}
		if event == nil {
			res.loaded = got
			return nil
		}
		handler, err := got.handler(name)
		if err != nil {
			return err
		}
		out, err := rt.Call1(t, handler, toValue(r, event))
		if err != nil || out.IsNil() {
			return err
		}
		if tb, ok := out.TryTable(); ok {
			if v, ok := verdicts[tb]; ok {
				res.verdict = v
				return nil
			}
		}
		return &Error{Text: "the rule must return nothing, doska.warn(text) or doska.refuse(text)"}
	})
	if reads.stop != nil {
		err = reads.stop
	}
	if err != nil {
		res = result{}
	}
	return res, err
}

// guard turns everything the engine can do wrong into an error; a panic never leaves it.
func guard(r *rt.Runtime, l Limits, f func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = &Error{Text: clean(fmt.Sprint("engine fault: ", p))}
		}
	}()
	millis := uint64(l.Time / time.Millisecond)
	if millis == 0 {
		millis = 1
	}
	_, err = r.MainThread().CallContext(rt.RuntimeContextDef{
		HardLimits:    rt.RuntimeResources{Millis: millis, Memory: l.Memory, Cpu: 1 << 40},
		RequiredFlags: rt.ComplyIoSafe | rt.ComplyCpuSafe | rt.ComplyMemSafe,
	}, f)
	return classify(err)
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	var term rt.ContextTerminationError
	if errors.As(err, &term) {
		if strings.HasPrefix(term.Error(), "memory") {
			return ErrMemory
		}
		return ErrTime
	}
	var own *Error
	if errors.As(err, &own) {
		return own
	}
	// The value of a Lua error may carry a hostile __tostring: only plain text is taken from it.
	if e, ok := rt.AsError(err); ok {
		if s, ok := e.Value().ToString(); ok {
			return &Error{Text: clean(s)}
		}
		return &Error{Text: "the script raised a value that is not a text"}
	}
	return &Error{Text: clean(err.Error())}
}

// Clean makes a text of a package fit to show.
func Clean(s string) string { return clean(s) }

// clean bounds a text of the script and drops control characters. The answer is a copy: string.sub of the engine gives
// a slice, and a few letters of it would keep the whole text of the script in memory.
func clean(s string) string {
	if len(s) > 4*MaxText {
		s = s[:4*MaxText]
	}
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(c rune) rune {
		if c == '\n' || c == '\t' {
			return ' '
		}
		if unicode.IsControl(c) || unicode.In(c, unicode.Bidi_Control) {
			return -1
		}
		return c
	}, s)
	if r := []rune(s); len(r) > MaxText {
		s = string(r[:MaxText])
	}
	return strings.Clone(strings.TrimSpace(s))
}

var removed = []string{"load", "loadfile", "dofile", "require", "package", "print", "warn", "collectgarbage", "loadstring"}

func newRuntime() (*rt.Runtime, *rt.Table) {
	starts.Add(1)
	r := rt.New(io.Discard)
	// the other loaders register themselves in package.loaded; the table is removed below
	lib.LoadLibs(r, base.LibLoader, packagelib.LibLoader, stringlib.LibLoader, tablelib.LibLoader, mathlib.LibLoader, utf8lib.LibLoader)
	env := r.GlobalEnv()
	for _, n := range removed {
		r.SetTable(env, rt.StringValue(n), rt.NilValue)
	}
	if s, ok := env.Get(rt.StringValue("string")).TryTable(); ok {
		r.SetTable(s, rt.StringValue("dump"), rt.NilValue)
	}
	return r, env
}

func registerAPI(r *rt.Runtime, env *rt.Table, settings map[string]any, got *loaded, verdicts map[*rt.Table]Verdict) {
	doska, rule := rt.NewTable(), rt.NewTable()
	r.SetEnv(env, "doska", rt.TableValue(doska))
	r.SetEnv(doska, "rule", rt.TableValue(rule))
	values := rt.NewTable()
	for k, v := range settings {
		r.SetTable(values, rt.StringValue(k), toValue(r, v))
	}
	r.SetEnv(doska, "settings", rt.TableValue(values))
	status := strings.TrimPrefix(luaapi.RuleStatus, "rule.")
	fns := []*rt.GoFunction{r.SetEnvGoFunc(rule, status, func(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
		if err := c.Check1Arg(); err != nil {
			return nil, err
		}
		if _, ok := c.Arg(0).TryCallable(); !ok {
			return nil, errors.New("doska.rule.status needs a function")
		}
		if !got.status.IsNil() {
			return nil, errors.New("doska.rule.status is called twice")
		}
		got.status = c.Arg(0)
		return c.Next(), nil
	}, 1, false), got.registerValidate(r, doska)}
	for _, a := range luaapi.Answers {
		kind := a.Name
		fns = append(fns, r.SetEnvGoFunc(doska, kind, func(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
			if err := c.Check1Arg(); err != nil {
				return nil, err
			}
			s, err := c.StringArg(0)
			if err != nil {
				return nil, err
			}
			if s = clean(s); s == "" {
				return nil, fmt.Errorf("doska.%s needs a text", kind)
			}
			tb := rt.NewTable()
			verdicts[tb] = Verdict{Kind: kind, Text: s}
			return c.PushingNext1(t.Runtime, rt.TableValue(tb)), nil
		}, 1, false))
	}
	fns = append(fns, registerHelpers(r, doska)...)
	rt.SolemnlyDeclareCompliance(rt.ComplyCpuSafe|rt.ComplyMemSafe|rt.ComplyIoSafe|rt.ComplyTimeSafe, fns...)
}

// registerGlobals gives a rule what a test file has not.
func registerGlobals(r *rt.Runtime, env *rt.Table, units []*code.Unit, out *Output) *modules {
	files := newModules(env, units)
	rt.SolemnlyDeclareCompliance(rt.ComplyCpuSafe|rt.ComplyMemSafe|rt.ComplyIoSafe|rt.ComplyTimeSafe,
		registerPrint(r, env, out), files.register(r))
	return files
}

// toValue copies plain Go data into Lua. The data is the board's own and already bounded.
func toValue(r *rt.Runtime, v any) rt.Value {
	switch x := v.(type) {
	case string:
		return rt.StringValue(x)
	case bool:
		return rt.BoolValue(x)
	case int:
		return rt.IntValue(int64(x))
	case int64:
		return rt.IntValue(x)
	case float64:
		return rt.FloatValue(x)
	case List:
		t := toValue(r, x.Items)
		r.SetTable(t.AsTable(), rt.StringValue("total"), rt.IntValue(int64(x.Total)))
		return t
	case []any:
		t := rt.NewTable()
		for i, e := range x {
			r.SetTable(t, rt.IntValue(int64(i+1)), toValue(r, e))
		}
		return rt.TableValue(t)
	case map[string]any:
		t := rt.NewTable()
		for k, e := range x {
			r.SetTable(t, rt.StringValue(k), toValue(r, e))
		}
		return rt.TableValue(t)
	}
	return rt.NilValue
}
