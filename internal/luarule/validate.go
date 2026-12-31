package luarule

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	rt "github.com/arnodel/golua/runtime"

	"github.com/menkar-dev/doska/internal/luaapi"
)

// Table is one doska.validate of a package as it was read: the words as plain data, what they mean is not known here.
type Table struct {
	File string
	Line int
	Name string
	// Words of the table, Func aside.
	Words map[string]any
	// Func: the table has a function under luaapi.WordRun.
	Func bool
}

// Tables the package registered when it was compiled, in the order of the calls.
func (p *Program) Tables() []Table { return p.tables }

// HasStatusRule reports whether the package called doska.rule.status.
func (p *Program) HasStatusRule() bool { return p.status }

// RunCheck asks the function of the check with that name, as Run asks the status rule.
func (p *Program) RunCheck(name string, event, settings map[string]any, l Limits) (Verdict, error) {
	if event == nil {
		event = map[string]any{}
	}
	return p.bounded(name, event, settings, l)
}

var starts atomic.Int64

// Starts is how many times the engine was started: a test holds the board to not starting it for a table.
func Starts() int64 { return starts.Load() }

// loaded is what the files of a package registered in one run.
type loaded struct {
	status  rt.Value
	tables  []Table
	funcs   map[string]rt.Value // by the name of the check
	pending []Table             // named, the table not given yet
	done    bool                // the files have run
	copied  copier
}

func newLoaded() *loaded {
	return &loaded{funcs: map[string]rt.Value{}, copied: copier{left: maxCopied}}
}

// handler is the function to ask; name "" is the status rule.
func (g *loaded) handler(name string) (rt.Value, error) {
	if name == "" {
		if g.status.IsNil() {
			return rt.NilValue, &Error{Text: "the package has no doska.rule.status"}
		}
		return g.status, nil
	}
	f, ok := g.funcs[name]
	if !ok {
		return rt.NilValue, &Error{Text: fmt.Sprintf("the package did not register the function of %q", name)}
	}
	return f, nil
}

// check is what loading alone tells.
func (g *loaded) check() error {
	g.done = true
	if len(g.pending) > 0 {
		t := g.pending[0]
		return &Error{Text: fmt.Sprintf("%s:%d: doska.validate %q has no table after the name", t.File, t.Line, t.Name)}
	}
	if g.status.IsNil() && len(g.tables) == 0 {
		return &Error{Text: `the package registers no rule: call doska.validate "name" { ... }`}
	}
	return nil
}

// callLine is the line of the package's file that made the call.
func callLine(c *rt.GoCont) (file string, line int) {
	for from := c.Next(); from != nil; from = from.Parent() {
		if d := from.DebugInfo(); d != nil && d.CurrentLine > 0 && strings.HasSuffix(d.Source, ".lua") {
			return d.Source, int(d.CurrentLine)
		}
	}
	return "", 0
}

// registerValidate gives doska.validate "name" { ... }: a function that returns the one taking the table.
func (g *loaded) registerValidate(r *rt.Runtime, doska *rt.Table) *rt.GoFunction {
	const full = "doska." + luaapi.Validate
	return r.SetEnvGoFunc(doska, luaapi.Validate, func(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
		if g.done {
			return nil, errors.New(full + " is called while the file loads, not inside a rule")
		}
		if err := c.Check1Arg(); err != nil {
			return nil, err
		}
		name, ok := c.Arg(0).TryString()
		if !ok {
			return nil, errors.New(full + ` needs a name: doska.validate "name" { ... }`)
		}
		if len(name) > MaxText {
			return nil, errors.New(full + ": the name is too long")
		}
		one := Table{Name: strings.Clone(name)}
		one.File, one.Line = callLine(c)
		g.pending = append(g.pending, one)
		at := one
		take := t.Runtime.NewGoFunction(func(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
			if err := c.Check1Arg(); err != nil {
				return nil, err
			}
			i := slices.IndexFunc(g.pending, func(x Table) bool { return x.File == at.File && x.Line == at.Line && x.Name == at.Name })
			if i < 0 {
				return nil, fmt.Errorf("%s %q is given a table twice", full, at.Name)
			}
			tb, ok := c.Arg(0).TryTable()
			if !ok {
				return nil, fmt.Errorf("%s %q needs a table", full, at.Name)
			}
			g.pending = slices.Delete(g.pending, i, i+1)
			return c.Next(), g.add(at, tb)
		}, full, 1, false)
		rt.SolemnlyDeclareCompliance(rt.ComplyCpuSafe|rt.ComplyMemSafe|rt.ComplyIoSafe|rt.ComplyTimeSafe, take)
		return c.PushingNext1(t.Runtime, rt.FunctionValue(take)), nil
	}, 1, false)
}

func (g *loaded) add(t Table, tb *rt.Table) error {
	t.Words = map[string]any{}
	for k := rt.NilValue; ; {
		next, val, ok := tb.Next(k)
		if !ok || next.IsNil() {
			break
		}
		k = next
		word, ok := k.TryString()
		if !ok {
			return fmt.Errorf("doska.validate %q: every value needs a word before it: word = value", t.Name)
		}
		if err := g.copied.pay(len(word)); err != nil {
			return err
		}
		if _, ok := val.TryCallable(); ok && word == luaapi.WordRun {
			t.Func, g.funcs[t.Name] = true, val
			continue
		}
		v, err := g.copied.value(val, 0)
		if err != nil {
			return fmt.Errorf("doska.validate %q: %s: %w", t.Name, clean(word), err)
		}
		t.Words[strings.Clone(word)] = v
	}
	g.tables = append(g.tables, t)
	return nil
}
