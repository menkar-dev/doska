package luarule

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	rt "github.com/arnodel/golua/runtime"
)

var test = Limits{Time: 50 * time.Millisecond, Memory: 16 << 20}

func rule(body string) string { return "doska.rule.status(function(e) " + body + " end)" }

func ask(t *testing.T, src string, event map[string]any) (Verdict, error) {
	t.Helper()
	p, err := Compile([]File{{Name: "main.lua", Source: []byte(src)}}, nil, test)
	if err != nil {
		return Verdict{}, err
	}
	return p.Run(event, nil, test)
}

var normal = rule(`for _, p in ipairs(e.pulls) do if p.tests == "failed" then return doska.refuse("Tests failed: #" .. p.number) end end
if #e.pulls == 0 then return doska.warn("No pull request") end`)

func TestVerdicts(t *testing.T) {
	for _, c := range []struct {
		pulls []any
		want  Verdict
	}{
		{[]any{map[string]any{"tests": "failed", "number": 7}}, Verdict{"refuse", "Tests failed: #7"}},
		{[]any{}, Verdict{"warn", "No pull request"}},
		{[]any{map[string]any{"tests": "passed", "number": 7}}, Verdict{}},
	} {
		got, err := ask(t, normal, map[string]any{"pulls": c.pulls})
		if err != nil || got != c.want {
			t.Errorf("%v: %v %v, want %v", c.pulls, got, err, c.want)
		}
	}
}

// Sources a package may hold: each must end in an error inside the limits and leave the engine usable.
func TestHostileScripts(t *testing.T) {
	cases := map[string]string{
		"loop":         rule(`while true do end`),
		"loop_at_load": `while true do end`,
		"loop_pcall":   rule(`while true do pcall(function() while true do end end) end`),
		"pcall_memory": rule(`while true do pcall(function() local t={} while true do t[#t+1]=("x"):rep(1000) end end) end`),
		"rep_4gb":      rule(`return #string.rep("x", 4*1024*1024*1024)`),
		"rep_sep":      rule(`return #string.rep("", 1<<40, "ab")`),
		"rep_double":   rule(`local s="x" while true do s=s..s end`),
		"tables":       rule(`local t={} for i=1,1e9 do t[i]={} end`),
		"garbage":      rule(`for i=1,1e9 do local t={i} end`),
		"unpack":       rule(`return select("#", table.unpack({}, 1, 1e8))`),
		"move":         rule(`return table.move({1}, 1, 1e12, 2)`),
		"pattern":      rule(`return string.find(("a"):rep(30000), ("a-"):rep(30).."b")`),
		"pattern2":     rule(`return string.match(("a"):rep(200000), ".-.-.-.-b")`),
		"gsub":         rule(`return #string.gsub(("a"):rep(1000000), "a", ("b"):rep(1000))`),
		"format":       rule(`return #string.format("%999999999d", 1)`),
		"recursion":    rule(`local function f(n) return 1+f(n+1) end return f(1)`),
		"rec_sort":     rule(`local function f() table.sort({3,2,1},function(a,b) f() return a<b end) end f()`),
		"rec_gsub":     rule(`local function f() return (string.gsub("a","a",function() return f() end)) end f()`),
		"rec_index":    rule(`local t={} setmetatable(t,{__index=function(t,k) return t[k.."x"] end}) return t.a`),
		"rec_tostring": rule(`local t t=setmetatable({},{__tostring=function() return tostring(t) end}) return tostring(t)`),
		"sort_bad":     rule(`local t={} for i=1,1e5 do t[i]=i end table.sort(t,function() return true end)`),
		"close_loop":   rule(`local x<close> = setmetatable({},{__close=function() while true do end end}) while true do end`),
		"gc_loop":      rule(`setmetatable({},{__gc=function() while true do end end}) while true do end`),
		"error_object": rule(`error(setmetatable({},{__tostring=function() while true do end end}))`),
		"error_nil":    rule(`error(nil)`),
		"wrong_return": rule(`return "no"`),
		"forged":       rule(`return {kind="refuse", text="x"}`),
		"src_parens":   rule("return " + strings.Repeat("(", 30000) + "1" + strings.Repeat(")", 30000)),
		"src_tables":   "return " + strings.Repeat("{", 60000),
		"src_blocks":   strings.Repeat("do ", 20000),
		"no_rule":      `local x = 1`,
		"syntax":       `this is not lua`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			at := time.Now()
			_, err := ask(t, src, map[string]any{})
			if err == nil {
				t.Error("no error")
			}
			if d := time.Since(at); d > 2*time.Second {
				t.Errorf("took %v", d)
			}
			if v, err := ask(t, normal, map[string]any{"pulls": []any{}}); err != nil || v.Kind != "warn" {
				t.Fatalf("the next rule: %v %v", v, err)
			}
		})
	}
	defer drain(t)
	// one step of the engine that takes long: its own clock is looked at too rarely to stop these in time
	slow := map[string]string{
		"compare_long_strings": rule(`local a, b = ("x"):rep(7000000), ("x"):rep(7000000) while true do if a == b then end end`),
		"next_on_emptied":      rule(`local t = {} for i = 1, 100000 do t[i] = i end for i = 1, 100000 do t[i] = nil end while true do next(t) end`),
	}
	for name, src := range slow {
		t.Run(name, func(t *testing.T) {
			p, err := Compile([]File{{Name: "main.lua", Source: []byte(src)}}, nil, test)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Now()
			_, err = p.Run(map[string]any{}, nil, test)
			if d := time.Since(at); err == nil || d > 200*time.Millisecond {
				t.Errorf("%v after %v", err, d)
			}
			if !errors.Is(err, ErrTime) {
				t.Error("not stopped by time:", err)
			}
			if v, err := ask(t, normal, map[string]any{"pulls": []any{}}); err != nil || v.Kind != "warn" {
				t.Fatalf("the next rule: %v %v", v, err)
			}
		})
	}
}

// drain waits for the engine to end what was left behind, so that the next test does not meet the cap.
func drain(t *testing.T) {
	t.Helper()
	for at := time.Now(); abandoned.Load()+abandonedTrial.Load() > 0; time.Sleep(10 * time.Millisecond) {
		if time.Since(at) > time.Minute {
			t.Fatal("the engine does not end what was left behind")
		}
	}
}

const endless = `local a, b = ("x"):rep(7000000), ("x"):rep(7000000) while true do if a == b then end end`

func compiled(t *testing.T, body string) *Program {
	t.Helper()
	p, err := Compile([]File{{Name: "main.lua", Source: []byte(rule(body))}}, nil, test)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAbandonedCallsAreBounded(t *testing.T) {
	drain(t)
	defer drain(t)
	trial := test
	trial.Trial = true
	for _, c := range []struct {
		limits Limits
		left   *atomic.Int32
		most   int32
	}{{test, &abandoned, maxAbandoned}, {trial, &abandonedTrial, maxTrial}} {
		drain(t)
		programs := make([]*Program, 3*c.most)
		for i := range programs {
			programs[i] = compiled(t, endless)
		}
		for _, p := range programs {
			p.Run(map[string]any{}, nil, c.limits)
		}
		last := programs[len(programs)-1]
		if n := c.left.Load(); n > c.most {
			t.Errorf("%d calls left behind", n)
		}
		at := time.Now()
		if _, err := last.Run(map[string]any{}, nil, c.limits); !errors.Is(err, ErrBusy) && !errors.Is(err, ErrTime) {
			t.Error(err)
		}
		if n, d := c.left.Load(), time.Since(at); n == c.most && d > 20*time.Millisecond {
			t.Errorf("over the cap a call still waited %v", d)
		}
	}
}

// Calls that never end, of the editor and of one extension, leave a place for the rule of another.
func TestLeftBehindCallsLeaveAPlace(t *testing.T) {
	drain(t)
	defer drain(t)
	bad, good := compiled(t, endless), compiled(t, `return doska.warn("asked")`)
	trial := test
	trial.Trial = true
	for name, l := range map[string]Limits{"editor": trial, "one extension": test} {
		for range 2 * maxAbandoned {
			bad.Run(map[string]any{}, nil, l)
		}
		if v, err := good.Run(map[string]any{}, nil, test); err != nil || v.Text != "asked" {
			t.Errorf("after calls of %s: %v %v", name, v, err)
		}
	}
}

func TestRunStopsAtTheLimit(t *testing.T) {
	p, err := Compile([]File{{Name: "main.lua", Source: []byte(rule(`while e.go do end`))}}, nil, test)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	_, err = p.Run(map[string]any{"go": true}, nil, test)
	if d := time.Since(at); !errors.Is(err, ErrTime) || d > 500*time.Millisecond {
		t.Fatalf("%v after %v", err, d)
	}
}

func TestErrorTextIsBoundedAndPlain(t *testing.T) {
	_, err := ask(t, rule(`error(("x\27\7"):rep(100000), 0)`), map[string]any{})
	var own *Error
	if !errors.As(err, &own) || len([]rune(own.Text)) > MaxText || strings.ContainsAny(own.Text, "\x1b\x07") {
		t.Fatalf("%T %.80q", err, err)
	}
}

func TestStateIsNotKeptBetweenCalls(t *testing.T) {
	p, err := Compile([]File{{Name: "main.lua", Source: []byte(`n = 0 ` + rule(`n = n + 1 if n > 1 then return doska.refuse("kept") end`))}}, nil, test)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if v, err := p.Run(nil, nil, test); err != nil || v.Kind != "" {
			t.Fatalf("%v %v", v, err)
		}
	}
}

func TestEveryGlobalName(t *testing.T) {
	r, env := newRuntime()
	registerAPI(r, env, nil, newLoaded(), map[*rt.Table]Verdict{})
	registerReads(r, env, newLoaded(), Limits{}, nil)
	registerGlobals(r, env, nil, nil)
	var names []string
	walk := func(prefix string, tb *rt.Table, f func(string, rt.Value)) {
		k := rt.NilValue
		for {
			nk, v, ok := tb.Next(k)
			if !ok || nk.IsNil() {
				return
			}
			k = nk
			s, _ := k.ToString()
			f(prefix+s, v)
		}
	}
	walk("", env, func(n string, v rt.Value) {
		names = append(names, n)
		if tb, ok := v.TryTable(); ok && n != "_G" {
			walk(n+".", tb, func(n string, _ rt.Value) { names = append(names, n) })
		}
	})
	slices.Sort(names)
	got := strings.Join(names, " ")
	const want = "_G _VERSION assert doska doska.date_add doska.date_diff doska.issue doska.pick doska.refuse doska.related doska.rule doska.search doska.settings doska.validate doska.warn error getmetatable ipairs math math.abs math.acos math.asin math.atan math.ceil math.cos math.deg math.exp math.floor math.fmod math.frexp math.huge math.ldexp math.log math.max math.maxinteger math.min math.mininteger math.modf math.pi math.rad math.random math.randomseed math.sin math.sqrt math.tan math.tointeger math.type math.ult next pairs pcall print rawequal rawget rawlen rawset require select setmetatable string string.byte string.char string.find string.format string.gmatch string.gsub string.len string.lower string.match string.pack string.packsize string.rep string.reverse string.sub string.unpack string.upper table table.concat table.create table.insert table.move table.pack table.remove table.sort table.unpack tonumber tostring type utf8 utf8.char utf8.charpattern utf8.codepoint utf8.codes utf8.len utf8.offset xpcall"
	if got != want {
		t.Fatalf("the names a script sees changed:\n%s", got)
	}
}

// A short piece of a large text must not keep the large one alive.
func TestShortTextsDoNotHoldLargeOnes(t *testing.T) {
	const n, large = 20, 10 << 20
	limits := Limits{Time: 5 * time.Second, Memory: 16 << 20}
	big := fmt.Sprintf("local s = ('x'):rep(%d) ", large)
	refuse, err := Compile([]File{{Name: "main.lua", Source: []byte(rule(big + "return doska.refuse(s:sub(1, 8))"))}}, nil, limits)
	if err != nil {
		t.Fatal(err)
	}
	for name, one := range map[string]func() (any, error){
		"answer": func() (any, error) { return refuse.Run(map[string]any{}, nil, limits) },
		"error": func() (any, error) {
			_, err := Record(File{Name: "tests/a.lua", Source: []byte(big + "error(s:sub(1, 8), 0)")}, []string{"test"}, limits)
			if err == nil || !strings.Contains(err.Error(), "xxxxxxxx") {
				return nil, fmt.Errorf("the error of the script: %v", err)
			}
			return err, nil
		},
		"name of a case": func() (any, error) {
			return Record(File{Name: "tests/a.lua", Source: []byte(big + "test(s:sub(1, 8))")}, []string{"test"}, limits)
		},
		"key of a table": func() (any, error) {
			return Record(File{Name: "tests/a.lua", Source: []byte(big + "test({[s:sub(1, 8)] = 1})")}, []string{"test"}, limits)
		},
	} {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		held := make([]any, n)
		for i := range held {
			if held[i], err = one(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 3*large {
			t.Errorf("%s: %d answers hold %d MB", name, n, grew>>20)
		}
		runtime.KeepAlive(held)
	}
}
