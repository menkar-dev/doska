package luarule

import (
	"errors"
	"fmt"
	"strings"
	"time"

	rt "github.com/arnodel/golua/runtime"

	"github.com/menkar-dev/doska/internal/luaapi"
)

// Reader answers a function of luaapi.Reads in the time that is left. The arguments are plain data, an issue is its key.
// ErrTime and a LostError end the call; any other error is a fault of the script, with its line.
type Reader func(name string, args []any, left time.Duration) (any, error)

// List is a list with the field total.
type List struct {
	Items []any
	Total int
}

// LostError: what the write runs in is broken, so the write cannot go on.
type LostError struct{ Err error }

func (e *LostError) Error() string { return e.Err.Error() }
func (e *LostError) Unwrap() error { return e.Err }

func isLost(err error) bool {
	var lost *LostError
	return errors.As(err, &lost)
}

// ErrReads: a script cannot catch it, as it cannot catch the limit of time.
var ErrReads = &Error{Text: fmt.Sprintf("a rule reads the board at most %d times in one call", luaapi.MaxReads)}

// reader is how the goroutine of a call asks the one that waits for it.
type reader func(name string, args []any) (any, error)

type boardAsk struct {
	name string
	args []any
	got  chan boardAnswer
}

type boardAnswer struct {
	value any
	err   error
}

func askFor(asks chan<- boardAsk, gone <-chan struct{}, name string, args []any) (any, error) {
	a := boardAsk{name, args, make(chan boardAnswer, 1)}
	select {
	case asks <- a:
	case <-gone:
		return nil, ErrTime
	}
	select {
	case got := <-a.got:
		return got.value, got.err
	case <-gone:
		return nil, ErrTime
	}
}

// readState is of one call.
type readState struct {
	made int
	stop error // what ended the call: a script that catches it changes nothing
}

func registerReads(r *rt.Runtime, env *rt.Table, g *loaded, l Limits, read reader) *readState {
	s := &readState{}
	doska := env.Get(rt.StringValue("doska")).AsTable()
	var fns []*rt.GoFunction
	for _, f := range luaapi.Reads {
		full := "doska." + f.Name
		fns = append(fns, r.SetEnvGoFunc(doska, f.Name, func(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
			fault := func(err error) (rt.Cont, error) {
				return nil, fmt.Errorf("%s: %s", full, clean(err.Error()))
			}
			end := func(err error) (rt.Cont, error) {
				s.stop = err
				t.TerminateContext("%s", err)
				return nil, err
			}
			switch {
			case s.stop != nil:
				return end(s.stop)
			case !g.done:
				return fault(errors.New("it is called inside a rule, not while the file loads"))
			case l.Read == nil:
				return fault(errors.New("there is no board to read"))
			}
			args, err := readArgs(f.Name, c.Etc())
			if err != nil {
				return fault(err)
			}
			if s.made == luaapi.MaxReads {
				return end(ErrReads)
			}
			s.made++
			v, err := read(f.Name, args)
			if isLost(err) || errors.Is(err, ErrTime) {
				return end(err)
			}
			if err != nil {
				return fault(err)
			}
			return c.PushingNext1(t.Runtime, toValue(t.Runtime, v)), nil
		}, 0, true))
	}
	rt.SolemnlyDeclareCompliance(rt.ComplyCpuSafe|rt.ComplyMemSafe|rt.ComplyIoSafe|rt.ComplyTimeSafe, fns...)
	return s
}

// MaxQuery is how long the text of a search and one value of it may be, in bytes.
const MaxQuery = 4000

func readArgs(name string, given []rt.Value) ([]any, error) {
	arg := func(i int) rt.Value {
		if i < len(given) {
			return given[i]
		}
		return rt.NilValue
	}
	text := func(v rt.Value, what string) (string, error) {
		s, ok := v.TryString()
		if !ok {
			return "", errors.New(what + " must be a text")
		}
		if len(s) > MaxQuery {
			return "", errors.New(what + " is too long")
		}
		return strings.Clone(s), nil
	}
	switch name {
	case luaapi.ReadIssue:
		key, err := text(arg(0), "the key of an issue")
		return []any{key}, err
	case luaapi.ReadRelated:
		tb, ok := arg(0).TryTable()
		if !ok {
			return nil, errors.New("the first value must be an issue, such as e.issue")
		}
		// a neighbour in another project has no key, and nothing is known of its own neighbours
		key := ""
		if hidden, _ := tb.Get(rt.StringValue("hidden")).TryBool(); !hidden {
			var err error
			if key, err = text(tb.Get(rt.StringValue("key")), "the key of the issue"); err != nil {
				return nil, err
			}
		}
		kind, err := text(arg(1), "the kind of the relation")
		return []any{key, kind}, err
	}
	jql, err := text(arg(0), "the query")
	if err != nil {
		return nil, err
	}
	out := []any{jql}
	for i := 1; i < len(given); i++ {
		what := fmt.Sprintf("value %d of the query", i)
		if s, ok := given[i].TryString(); ok {
			if len(s) > MaxQuery {
				return nil, errors.New(what + " is too long")
			}
			out = append(out, strings.Clone(s))
			continue
		}
		v, err := (&copier{left: valueCost}).value(given[i], maxDepth)
		if err != nil || v == nil {
			return nil, errors.New(what + " must be a text, a number or a boolean")
		}
		out = append(out, v)
	}
	return out, nil
}
