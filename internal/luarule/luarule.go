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
	units []*code.Unit
	left  atomic.Int32 // its calls left behind
}

var compileLimits = Limits{Time: time.Second, Memory: 64 << 20}

// Compile builds the files, in the order given, and runs them once, within the limits of a call, to see that they
// register a rule.
func Compile(files []File, settings map[string]any, trial Limits) (*Program, error) {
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
	trial.Trial = true
	if _, err := p.bounded(nil, settings, trial); err != nil {
		return nil, err
	}
	return p, nil
}

// Run asks the rule about one change. Everything, loading included, is inside the limits.
// settings is what doska.settings holds.
func (p *Program) Run(event, settings map[string]any, l Limits) (Verdict, error) {
	if event == nil {
		event = map[string]any{}
	}
	return p.bounded(event, settings, l)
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

// bounded touches nothing of the caller after it returns but Output: the goroutine only reads the program and the event.
func (p *Program) bounded(event, settings map[string]any, l Limits) (Verdict, error) {
	all, most := &abandoned, int32(maxAbandoned)
	if l.Trial {
		all, most = &abandonedTrial, maxTrial
	}
	if all.Load() >= most || p.left.Load() >= maxOfOne {
		return Verdict{}, ErrBusy
	}
	type result struct {
		v   Verdict
		err error
	}
	done := make(chan result, 1)
	var settled atomic.Bool // by whoever comes first: the end of the call or the end of the waiting
	go func() {
		v, err := p.run(event, settings, l)
		if !settled.CompareAndSwap(false, true) {
			all.Add(-1)
			p.left.Add(-1)
		}
		done <- result{v, err}
	}()
	timer := time.NewTimer(l.Time + graceTime)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.v, r.err
	case <-timer.C:
	}
	if settled.CompareAndSwap(false, true) {
		all.Add(1)
		p.left.Add(1)
		return Verdict{}, ErrTime
	}
	r := <-done
	return r.v, r.err
}

// run with a nil event only loads the package.
func (p *Program) run(event, settings map[string]any, l Limits) (v Verdict, err error) {
	// this goroutine has nobody above it to catch a panic
	defer func() {
		if p := recover(); p != nil {
			v, err = Verdict{}, &Error{Text: clean(fmt.Sprint("engine fault: ", p))}
		}
	}()
	r, env := newRuntime()
	var handler rt.Value
	verdicts := map[*rt.Table]Verdict{}
	registerAPI(r, env, settings, &handler, verdicts)
	files := registerGlobals(r, env, p.units, l.Print)
	err = guard(r, l, func() error {
		t := r.MainThread()
		for _, u := range p.units {
			if _, err := files.load(t, u.Source); err != nil {
				return err
			}
		}
		if handler.IsNil() {
			return &Error{Text: "the package registers no rule: call doska.rule.status(function(e) ... end)"}
		}
		if event == nil {
			return nil
		}
		out, err := rt.Call1(t, handler, toValue(r, event))
		if err != nil || out.IsNil() {
			return err
		}
		if tb, ok := out.TryTable(); ok {
			if got, ok := verdicts[tb]; ok {
				v = got
				return nil
			}
		}
		return &Error{Text: "the rule must return nothing, doska.warn(text) or doska.refuse(text)"}
	})
	if err != nil {
		v = Verdict{}
	}
	return v, err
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

func registerAPI(r *rt.Runtime, env *rt.Table, settings map[string]any, handler *rt.Value, verdicts map[*rt.Table]Verdict) {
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
		if !handler.IsNil() {
			return nil, errors.New("doska.rule.status is called twice")
		}
		*handler = c.Arg(0)
		return c.Next(), nil
	}, 1, false)}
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
