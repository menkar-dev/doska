package luarule

import (
	"errors"
	"fmt"
	"time"

	rt "github.com/arnodel/golua/runtime"
	"github.com/menkar-dev/doska/internal/luaapi"
)

// MaxDays is how far the functions of dates go.
const MaxDays = 3660

func registerHelpers(r *rt.Runtime, doska *rt.Table) []*rt.GoFunction {
	return []*rt.GoFunction{
		r.SetEnvGoFunc(doska, "pick", pick, 2, false),
		r.SetEnvGoFunc(doska, "date_add", dateAdd, 3, false),
		r.SetEnvGoFunc(doska, "date_diff", dateDiff, 3, false),
	}
}

func pick(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
	if err := c.CheckNArgs(2); err != nil {
		return nil, errors.New("doska.pick needs a list and what to look for")
	}
	list, ok := c.Arg(0).TryTable()
	if !ok {
		return nil, fmt.Errorf("doska.pick needs a list first, got %s", c.Arg(0).TypeName())
	}
	if list.Get(rt.IntValue(1)).IsNil() {
		if k, _, ok := list.Next(rt.NilValue); ok && !k.IsNil() {
			return nil, errors.New("doska.pick needs a list first, got a table with names")
		}
	}
	fits, err := fitting(t, c.Arg(1))
	if err != nil {
		return nil, err
	}
	out, n := rt.NewTable(), int64(0)
	for i := int64(1); ; i++ {
		t.RequireCPU(1)
		item := list.Get(rt.IntValue(i))
		if item.IsNil() {
			return c.PushingNext1(t.Runtime, rt.TableValue(out)), nil
		}
		ok, err := fits(item)
		if err != nil {
			return nil, err
		}
		if ok {
			n++
			t.SetTable(out, rt.IntValue(n), item)
		}
	}
}

func fitting(t *rt.Thread, what rt.Value) (func(rt.Value) (bool, error), error) {
	if want, ok := what.TryTable(); ok {
		type field struct{ key, value rt.Value }
		var fields []field
		for k := rt.NilValue; ; {
			next, v, ok := want.Next(k)
			if !ok || next.IsNil() {
				break
			}
			k = next
			name, isText := k.TryString()
			if !isText {
				return nil, errors.New("doska.pick: give one value, a table of fields or a function, not a list")
			}
			if _, nested := v.TryTable(); nested {
				return nil, fmt.Errorf("doska.pick: %s is a table, compare it in a function", clean(name))
			}
			t.RequireSize(64)
			fields = append(fields, field{k, v})
		}
		return func(item rt.Value) (bool, error) {
			tb, ok := item.TryTable()
			if !ok {
				return false, nil
			}
			for _, f := range fields {
				t.RequireCPU(1)
				if same, _ := rt.RawEqual(tb.Get(f.key), f.value); !same {
					return false, nil
				}
			}
			return true, nil
		}, nil
	}
	if _, ok := what.TryCallable(); ok {
		return func(item rt.Value) (bool, error) {
			v, err := rt.Call1(t, what, item)
			return rt.Truth(v), err
		}, nil
	}
	if what.IsNil() {
		return nil, errors.New("doska.pick needs what to look for, got nil")
	}
	return func(item rt.Value) (bool, error) {
		same, _ := rt.RawEqual(item, what)
		return same, nil
	}, nil
}

func dateArg(c *rt.GoCont, n int, name string) (time.Time, error) {
	if s, ok := c.Arg(n).TryString(); ok && len(s) == len(time.DateOnly) {
		if d, err := time.Parse(time.DateOnly, s); err == nil {
			return d, nil
		}
	}
	return time.Time{}, fmt.Errorf("doska.%s needs a date like 2026-12-31 as argument %d", name, n+1)
}

func workArg(c *rt.GoCont, name string) (bool, error) {
	if c.NArgs() < 3 || c.Arg(2).IsNil() {
		return false, nil
	}
	if s, ok := c.Arg(2).TryString(); ok && s == luaapi.UnitWork {
		return true, nil
	}
	return false, fmt.Errorf("doska.%s takes %q or nothing as argument 3", name, luaapi.UnitWork)
}

func isWork(d time.Time) bool { return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday }

func tooFar(name string) error {
	return fmt.Errorf("doska.%s goes at most %d days", name, MaxDays)
}

func dateAdd(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
	const name = "date_add"
	if err := c.CheckNArgs(2); err != nil {
		return nil, errors.New("doska.date_add needs a date and a number of days")
	}
	d, err := dateArg(c, 0, name)
	if err != nil {
		return nil, err
	}
	n, err := c.IntArg(1)
	if err != nil {
		return nil, errors.New("doska.date_add needs a whole number of days as argument 2")
	}
	work, err := workArg(c, name)
	if err != nil {
		return nil, err
	}
	if n > MaxDays || n < -MaxDays {
		return nil, tooFar(name)
	}
	t.RequireCPU(1 + uint64(max(n, -n)))
	if work {
		step := 1
		if n < 0 {
			step, n = -1, -n
		}
		for n > 0 {
			if d = d.AddDate(0, 0, step); isWork(d) {
				n--
			}
		}
	} else {
		d = d.AddDate(0, 0, int(n))
	}
	if d.Year() < 0 || d.Year() > 9999 {
		return nil, tooFar(name)
	}
	return c.PushingNext1(t.Runtime, rt.StringValue(d.Format(time.DateOnly))), nil
}

// dateDiff with working days counts those after the first date up to the second, that one too, so that date_add(a, date_diff(a, b)) is b for a
// working b.
func dateDiff(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
	const name = "date_diff"
	if err := c.CheckNArgs(2); err != nil {
		return nil, errors.New("doska.date_diff needs two dates")
	}
	from, err := dateArg(c, 0, name)
	if err != nil {
		return nil, err
	}
	to, err := dateArg(c, 1, name)
	if err != nil {
		return nil, err
	}
	work, err := workArg(c, name)
	if err != nil {
		return nil, err
	}
	n := int(to.Sub(from) / (24 * time.Hour))
	if n > MaxDays || n < -MaxDays {
		return nil, tooFar(name)
	}
	t.RequireCPU(1 + uint64(max(n, -n)))
	if work {
		step := 1
		if n < 0 {
			step = -1
		}
		n = 0
		for d := from; !d.Equal(to); {
			if d = d.AddDate(0, 0, step); isWork(d) {
				n += step
			}
		}
	}
	return c.PushingNext1(t.Runtime, rt.IntValue(int64(n))), nil
}
