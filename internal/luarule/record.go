package luarule

import (
	"errors"
	"fmt"
	"strings"

	rt "github.com/arnodel/golua/runtime"
)

// Call is one call a test file made, its arguments as plain Go data.
type Call struct {
	Name string
	Line int
	Args []any
}

const maxDepth = 16

// Calls copied out are Go memory that the engine does not count.
const (
	MaxCalls  = 500
	maxCopied = 1 << 20 // bytes of one file, a value of any kind counted as valueCost and its text
	valueCost = 32
)

var (
	ErrCalls  = fmt.Errorf("too many cases: at most %d", MaxCalls)
	errCopied = fmt.Errorf("the tables of the file are too large: at most %d MB together", maxCopied>>20)
)

type copier struct{ left int }

func (c *copier) pay(n int) error {
	if c.left -= n; c.left < 0 {
		return errCopied
	}
	return nil
}

// Record runs a file in the same sandbox as a rule and notes its calls of the given functions.
func Record(f File, names []string, l Limits) (calls []Call, err error) {
	r, env := newRuntime()
	var fns []*rt.GoFunction
	out := &copier{left: maxCopied}
	var full error // stays: a script may catch the error and go on
	for _, name := range names {
		fns = append(fns, r.SetEnvGoFunc(env, name, func(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
			if full != nil {
				return nil, full
			}
			call := Call{Name: name}
			// the outermost line of the file: through a helper of the test, the line that called the helper
			for from := c.Next(); from != nil; from = from.Parent() {
				if d := from.DebugInfo(); d != nil && d.Source == f.Name && d.CurrentLine > 0 {
					call.Line = int(d.CurrentLine)
				}
			}
			at := func(err error) error {
				err = fmt.Errorf("%s:%d: %w", f.Name, call.Line, err)
				if errors.Is(err, errCopied) || errors.Is(err, ErrCalls) {
					calls, full = nil, err
				}
				return err
			}
			if len(calls) == MaxCalls {
				return nil, at(ErrCalls)
			}
			for _, a := range c.Etc() {
				v, err := out.value(a, 0)
				if err != nil {
					return nil, at(err)
				}
				call.Args = append(call.Args, v)
			}
			calls = append(calls, call)
			return c.Next(), nil
		}, 0, true))
	}
	rt.SolemnlyDeclareCompliance(rt.ComplyCpuSafe|rt.ComplyMemSafe|rt.ComplyIoSafe|rt.ComplyTimeSafe, fns...)
	err = guard(r, l, func() error {
		u, _, err := r.CompileLuaChunk(f.Name, f.Source)
		if err != nil {
			return err
		}
		_, err = rt.Call1(r.MainThread(), rt.FunctionValue(r.LoadLuaUnit(u, rt.TableValue(env))))
		return err
	})
	if full != nil {
		return nil, full
	}
	return calls, err
}

// value copies a Lua value out. A table with the keys 1..n is a list, one with text keys a map.
func (c *copier) value(v rt.Value, depth int) (any, error) {
	if err := c.pay(valueCost); err != nil {
		return nil, err
	}
	if v.IsNil() {
		return nil, nil
	}
	if s, ok := v.TryString(); ok {
		return strings.Clone(s), c.pay(len(s))
	}
	if b, ok := v.TryBool(); ok {
		return b, nil
	}
	if i, ok := v.TryInt(); ok {
		return i, nil
	}
	if x, ok := v.TryFloat(); ok {
		return x, nil
	}
	t, ok := v.TryTable()
	if !ok {
		return nil, errors.New("only tables, texts, numbers and booleans can be given")
	}
	if depth == maxDepth {
		return nil, errors.New("the table is nested too deep")
	}
	m, byIndex := map[string]any{}, map[int64]any{}
	for k := rt.NilValue; ; {
		next, val, ok := t.Next(k)
		if !ok || next.IsNil() {
			break
		}
		k = next
		got, err := c.value(val, depth+1)
		if err != nil {
			return nil, err
		}
		if s, ok := k.TryString(); ok {
			if err := c.pay(len(s)); err != nil {
				return nil, err
			}
			m[strings.Clone(s)] = got
		} else if i, ok := k.TryInt(); ok {
			byIndex[i] = got
		} else {
			return nil, errors.New("a table key must be a text or an index")
		}
	}
	if len(byIndex) == 0 {
		return m, nil
	}
	list := make([]any, len(byIndex))
	for i := range list {
		got, ok := byIndex[int64(i+1)]
		if !ok || len(m) > 0 {
			return nil, errors.New("a table is either a list or has names, not both")
		}
		list[i] = got
	}
	return list, nil
}
