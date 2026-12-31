package extdev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luarule"
)

const manifestFile = "manifest.json"

// Problem is why files are not a package, or a test file does not load, and where; Line 0 when the place is not known.
type Problem struct {
	File         string
	Line, Column int // from 1; the column counts bytes
	Err          error
}

// Check says what `doska ext pack` says about the files, then looks at the test files the way `doska ext test` reads them.
// The error is that of ctx: what is found by then comes with it.
func Check(ctx context.Context, files []extension.File, types ...string) ([]Problem, error) {
	var out []Problem
	if _, err := BuildFiles(files, types...); err != nil {
		out = append(out, locate(files, err))
	}
	all := 0
	for _, f := range testFiles(files) {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		cases, err := casesOf(f)
		if all += len(cases); err == nil && all > luarule.MaxCalls {
			return append(out, Problem{File: f.Name, Err: luarule.ErrCalls}), nil
		}
		if err != nil {
			out = append(out, locate(files, err))
		}
	}
	return out, nil
}

func testFiles(files []extension.File) []luarule.File {
	var out []luarule.File
	for _, f := range files {
		if extension.IsTest(f.Name) && path.Ext(f.Name) == ".lua" {
			out = append(out, luarule.File{Name: f.Name, Source: []byte(f.Text)})
		}
	}
	slices.SortFunc(out, func(a, b luarule.File) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Outcome of one case; Broken is why the rule gave no answer.
type Outcome struct {
	Case   *Case
	Got    Answer
	Broken i18n.M
	Passed bool
}

// maxPrinted of all the cases of a run together, in bytes.
const maxPrinted = 256 << 10

// ErrNoTests: there is nothing to run.
var ErrNoTests = errors.New("no tests")

// RunAll runs every case. It stops at the end of ctx, and after a case that ran out of time: the next ones would too.
// all is how many cases there are.
func RunAll(ctx context.Context, files []extension.File, types ...string) (done []Outcome, all int, err error) {
	b, err := BuildFiles(files, types...)
	if err != nil {
		return nil, 0, err
	}
	var cases []*Case
	for _, f := range testFiles(files) {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		list, err := casesOf(f)
		if err != nil {
			return nil, 0, err
		}
		if cases = append(cases, list...); len(cases) > luarule.MaxCalls {
			return nil, 0, fmt.Errorf("%s:%d: %w", f.Name, list[0].Line, luarule.ErrCalls)
		}
	}
	if len(cases) == 0 {
		return nil, 0, ErrNoTests
	}
	printed := 0
	for _, c := range cases {
		if ctx.Err() != nil {
			break
		}
		got, broken, err := askRule(b, c)
		if err != nil {
			return nil, 0, fmt.Errorf("%s:%d: %w", c.File, c.Line, err)
		}
		if printed += len(got.Printed); printed > maxPrinted {
			got.Printed = luarule.PrintCut
		}
		done = append(done, Outcome{Case: c, Got: got, Broken: broken, Passed: c.passed(got)})
		if broken.Key == "ev.ext.time" || broken.Key == "ev.ext.busy" {
			break
		}
	}
	return done, len(cases), nil
}

func (c *Case) passed(got Answer) bool {
	return got.Kind == c.Want && got.Kind != issue.RuleBroken && strings.Contains(got.Text, c.Text)
}

// Locate finds the place an error of RunAll names.
func Locate(files []extension.File, err error) Problem { return locate(files, err) }

var placeRe = regexp.MustCompile(`^([A-Za-z0-9_./-]+\.lua):(\d+)(?::(\d+))?: `)

func locate(files []extension.File, err error) Problem {
	p := Problem{Err: err}
	text := err.Error()
	var me *i18n.MsgError
	if errors.As(err, &me) {
		if me.Key == "err.ext.script" {
			p.File, text = "main.lua", scriptText(me.Args)
		} else if me.Key == "err.ext.name" || me.Key == "err.ext.name_near" {
			text = fmt.Sprint(me.Args[0], ": ")
		} else if i := slices.IndexFunc(files, func(f extension.File) bool { return f.Name == manifestFile }); i >= 0 {
			if path, ok := manifestPath(me); ok {
				p.File = manifestFile
				p.Line, p.Column = manifestPlace([]byte(files[i].Text), path)
				return p
			}
		}
		// a mistake in a table starts with its place
		if place, ok := manifestArg(me, 0); ok && strings.HasPrefix(me.Key, "err.ext.check.") {
			text = place + ": "
		}
		for _, a := range me.Args {
			if name, ok := a.(string); ok && slices.ContainsFunc(files, func(f extension.File) bool { return f.Name == name }) {
				p.File = name
			}
		}
	}
	if m := placeRe.FindStringSubmatch(text); m != nil {
		p.File = m[1]
		p.Line, _ = strconv.Atoi(m[2])
		p.Column, _ = strconv.Atoi(m[3])
	}
	return p
}

// scriptText is the engine's own text inside err.ext.script.
func scriptText(args []any) string {
	for _, a := range args {
		if m, ok := a.(i18n.M); ok && len(m.Args) == 1 {
			if s, ok := m.Args[0].(string); ok {
				return s
			}
		}
	}
	return ""
}

// manifestPath is the key a refusal of the manifest is about: "version", "settings", or a field of one setting.
func manifestPath(e *i18n.MsgError) (manifestKey, bool) {
	arg := func(i int) string {
		s, _ := manifestArg(e, i)
		return s
	}
	switch e.Key {
	case "err.ext.manifest", "err.ext.key":
		return manifestKey{key: strings.TrimSuffix(arg(0), ".key")}, true
	case "err.ext.api":
		return manifestKey{key: "api"}, true
	case "err.ext.point":
		return manifestKey{key: "points"}, true
	case "err.ext.settings_many":
		return manifestKey{key: "settings"}, true
	case "err.ext.setting", "err.ext.setting_key":
		return manifestKey{setting: arg(0), key: arg(1)}, true
	case "err.ext.setting_type":
		return manifestKey{setting: arg(0), key: "type"}, true
	}
	return manifestKey{}, false
}

func manifestArg(e *i18n.MsgError, i int) (string, bool) {
	if i >= len(e.Args) {
		return "", false
	}
	s, ok := e.Args[i].(string)
	return s, ok
}

type manifestKey struct{ setting, key string }

// manifestPlace finds the line and column of a key; of the setting when the key is not there; 1:1 when nothing is.
func manifestPlace(text []byte, want manifestKey) (line, column int) {
	at := 0
	var v any
	var slip *json.SyntaxError
	if err := json.Unmarshal(text, &v); errors.As(err, &slip) {
		at = max(int(slip.Offset)-1, 0)
	} else if err == nil {
		at = keyOffset(text, want)
	}
	at = min(at, len(text))
	before := text[:at]
	return bytes.Count(before, []byte("\n")) + 1, at - (bytes.LastIndexByte(before, '\n') + 1) + 1
}

func keyOffset(text []byte, want manifestKey) int {
	d := json.NewDecoder(bytes.NewReader(text))
	type level struct {
		object, value bool // value: the next token of the object is a value
		key           string
	}
	var in []level
	found, setting := 0, 0 // setting: where the wanted one is named
	inSetting := false
	fields := map[string]int{} // of the setting being read
	for {
		from := int(d.InputOffset())
		tok, err := d.Token()
		if err != nil {
			return found
		}
		start := from + max(bytes.IndexAny(text[from:], `"{}[]0123456789-tfn`), 0)
		top := len(in) - 1
		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '{', '[':
				if top >= 0 {
					in[top].value = false
				}
				in = append(in, level{object: delim == '{'})
				if delim == '{' && len(in) == 3 && in[0].key == "settings" {
					inSetting, fields = false, map[string]int{}
				}
			default:
				if delim == '}' && len(in) == 3 && inSetting {
					found = setting
					if at, ok := fields[want.key]; ok {
						found = at
					}
				}
				in = in[:top]
			}
			continue
		}
		if top < 0 {
			return 0
		}
		if !in[top].object {
			continue
		}
		if !in[top].value {
			in[top].key, in[top].value = tok.(string), true
			if want.setting == "" && top == 0 && in[0].key == want.key {
				found = start
			}
			if top == 2 && in[0].key == "settings" {
				fields[in[top].key] = start
			}
			continue
		}
		in[top].value = false
		if s, ok := tok.(string); ok && want.setting != "" && top == 2 && in[0].key == "settings" && in[top].key == "key" && s == want.setting {
			inSetting, setting = true, start
		}
	}
}
