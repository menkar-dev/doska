package luarule

import (
	"fmt"
	"strings"

	"github.com/arnodel/golua/code"
	rt "github.com/arnodel/golua/runtime"
)

// modules runs every file of a package once in a call: in its turn, or earlier when another one requires it.
type modules struct {
	env     *rt.Table
	files   map[string]*module
	running []string // the chain of files that wait for each other
}

type module struct {
	unit          *code.Unit
	started, done bool
	value         rt.Value
	err           error
}

func newModules(env *rt.Table, units []*code.Unit) *modules {
	m := &modules{env: env, files: map[string]*module{}}
	for _, u := range units {
		m.files[u.Source] = &module{unit: u}
	}
	return m
}

func (m *modules) load(t *rt.Thread, file string) (rt.Value, error) {
	f := m.files[file]
	if f.done {
		return f.value, f.err
	}
	if f.started {
		return rt.NilValue, fmt.Errorf("require goes in a circle: %s", strings.Join(append(m.running, file), " -> "))
	}
	f.started = true
	m.running = append(m.running, file)
	f.value, f.err = rt.Call1(t, rt.FunctionValue(t.LoadLuaUnit(f.unit, rt.TableValue(m.env))))
	if f.err == nil && f.value.IsNil() {
		f.value = rt.BoolValue(true)
	}
	m.running = m.running[:len(m.running)-1]
	f.done = true
	return f.value, f.err
}

// register gives require: the files of the package by name, and nothing else.
func (m *modules) register(r *rt.Runtime) *rt.GoFunction {
	return r.SetEnvGoFunc(m.env, "require", func(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
		if err := c.Check1Arg(); err != nil {
			return nil, err
		}
		name, err := c.StringArg(0)
		if err != nil {
			return nil, err
		}
		if len(name) > MaxText {
			name = name[:MaxText]
		}
		file := strings.ReplaceAll(name, ".", "/") + ".lua"
		if m.files[file] == nil {
			return nil, fmt.Errorf("require %q: the package has no file %s", clean(name), clean(file))
		}
		v, err := m.load(t, file)
		if err != nil {
			return nil, err
		}
		return c.PushingNext1(t.Runtime, v), nil
	}, 1, false)
}
