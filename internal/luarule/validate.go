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

// The words are plain data; their meaning is not known here.
type Table struct {
	File string
	Line int
	Name string
	// Words of the table, Func aside.
	Words map[string]any
	// Func: the table has a function under luaapi.WordRun.
	Func bool
}

// in the order of the calls
func (p *Program) Tables() []Table { return p.tables }

func (p *Program) HasStatusRule() bool { return p.status }

func (p *Program) RunCheck(name string, event, settings map[string]any, l Limits) (Verdict, error) {
	if event == nil {
		event = map[string]any{}
	}
	return p.bounded(name, event, settings, l)
}

var starts atomic.Int64

// A test uses it to check that a table does not start the engine.
func Starts() int64 { return starts.Load() }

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

// name "" is the status rule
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

// registers doska.validate "name" { ... } as a function returning the one that takes the table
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
