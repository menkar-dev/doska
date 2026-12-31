package luarule

import (
	"strings"
	"sync"
	"unicode"

	"github.com/arnodel/golua/lib/base"
	rt "github.com/arnodel/golua/runtime"
)

// MaxPrinted is how much of what one call prints is kept, in bytes.
const MaxPrinted = 16 << 10

// PrintCut stands where the rest of what was printed is left out.
const PrintCut = "…"

// Output is what a rule prints. It has a lock of its own: a call left behind may still print.
type Output struct {
	mu   sync.Mutex
	b    strings.Builder
	full bool
}

func (o *Output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.TrimRight(o.b.String(), "\n")
}

func (o *Output) add(s string) (more bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.full {
		return false
	}
	if left := MaxPrinted - o.b.Len(); len(s) > left {
		s, o.full = strings.ToValidUTF8(s[:left], "")+PrintCut, true
	}
	o.b.WriteString(strings.Map(func(c rune) rune {
		if c != '\n' && c != '\t' && (unicode.IsControl(c) || unicode.In(c, unicode.Bidi_Control)) {
			return -1
		}
		return c
	}, strings.ToValidUTF8(s, "")))
	return !o.full
}

// registerPrint gives print, which never fails; with a nil out it does nothing.
func registerPrint(r *rt.Runtime, env *rt.Table, out *Output) *rt.GoFunction {
	return r.SetEnvGoFunc(env, "print", func(t *rt.Thread, c *rt.GoCont) (rt.Cont, error) {
		if out == nil {
			return c.Next(), nil
		}
		for i, v := range c.Etc() {
			if i > 0 && !out.add("\t") {
				return c.Next(), nil
			}
			s, err := base.ToString(t, v)
			if err != nil {
				s = v.TypeName()
			}
			t.RequireCPU(1 + uint64(min(len(s), MaxPrinted))/16)
			if !out.add(s) {
				return c.Next(), nil
			}
		}
		out.add("\n")
		return c.Next(), nil
	}, 0, true)
}
