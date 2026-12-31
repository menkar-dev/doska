package extension

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luarule"
	"github.com/menkar-dev/doska/internal/workflow"
)

type entry struct {
	name, text string
	mode       fs.FileMode
}

func pack(t *testing.T, files ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		h.SetMode(f.mode | 0o644)
		out, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		out.Write([]byte(f.text))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const good = `{"id":"tests-first","name":"Tests first","version":"1.0.0","api":1}`

var main0 = entry{name: "main.lua", text: `doska.rule.status(function(e) return helper(e) end)`}

func TestReadAndCompile(t *testing.T) {
	p, err := Read(pack(t, entry{name: "manifest.json", text: good}, main0, entry{name: "lib/helper.lua", text: `function helper() end`}))
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "tests-first" || len(p.Files) != 3 {
		t.Fatalf("%+v", p)
	}
	if _, err := p.Compile(); err != nil {
		t.Fatal(err)
	}
}

func TestReadRefuses(t *testing.T) {
	man := entry{name: "manifest.json", text: good}
	big := strings.Repeat(" ", MaxSource+1)
	bomb := entry{name: "README.md", text: strings.Repeat("a", 4<<20)}
	for name, c := range map[string]struct {
		data []byte
		key  string
	}{
		"not a zip":     {[]byte("hello"), "err.ext.not_zip"},
		"over 1 MB":     {make([]byte, MaxPackage+1), "err.ext.too_big"},
		"bomb":          {pack(t, man, main0, bomb), "err.ext.too_big"},
		"big source":    {pack(t, man, entry{name: "main.lua", text: big}), "err.ext.source_too_big"},
		"climbs out":    {pack(t, man, main0, entry{name: "../x.lua"}), "err.ext.file_name"},
		"absolute":      {pack(t, man, main0, entry{name: "/x.lua"}), "err.ext.file_name"},
		"backslash":     {pack(t, man, main0, entry{name: `a\x.lua`}), "err.ext.file_name"},
		"deep":          {pack(t, man, main0, entry{name: "a/b/x.lua"}), "err.ext.file_name"},
		"other kind":    {pack(t, man, main0, entry{name: "run.sh"}), "err.ext.file_name"},
		"link":          {pack(t, man, main0, entry{name: "x.lua", mode: fs.ModeSymlink}), "err.ext.file_name"},
		"twice":         {pack(t, man, main0, entry{name: "MAIN.lua"}), "err.ext.file_name"},
		"binary":        {pack(t, man, main0, entry{name: "x.lua", text: "\x1bLua\x00"}), "err.ext.not_text"},
		"no main":       {pack(t, man), "err.ext.no_file"},
		"no manifest":   {pack(t, main0), "err.ext.no_file"},
		"bad id":        {pack(t, entry{name: "manifest.json", text: `{"id":"A b","name":"n","version":"1","api":1}`}, main0), "err.ext.manifest"},
		"newer api":     {pack(t, entry{name: "manifest.json", text: `{"id":"ab","name":"n","version":"1","api":2}`}, main0), "err.ext.api"},
		"unknown key":   {pack(t, entry{name: "manifest.json", text: `{"id":"ab","name":"n","version":"1","api":1,"setings":[]}`}, main0), "err.ext.key"},
		"key by case":   {pack(t, entry{name: "manifest.json", text: `{"id":"ab","Name":"n","version":"1","api":1}`}, main0), "err.ext.key"},
		"unknown point": {pack(t, entry{name: "manifest.json", text: `{"id":"ab","name":"n","version":"1","api":1,"points":["on.changed"]}`}, main0), "err.ext.point"},
		"no point":      {pack(t, entry{name: "manifest.json", text: `{"id":"ab","name":"n","version":"1","api":1,"points":[]}`}, main0), "err.ext.manifest"},
		"newer, more":   {pack(t, entry{name: "manifest.json", text: `{"id":"ab","api":2,"hooks":1}`}, main0), "err.ext.api"},
		"no api":        {pack(t, entry{name: "manifest.json", text: `{"id":"ab","name":"n","version":"1"}`}, main0), "err.ext.manifest"},
		"many files":    {pack(t, append([]entry{man, main0}, make([]entry, MaxFiles)...)...), "err.ext.files"},
		"broken script": {pack(t, man, entry{name: "main.lua", text: "nonsense("}), "err.ext.script"},
	} {
		p, err := Read(c.data)
		if err == nil {
			_, err = p.Compile()
		}
		var got i18n.Localized
		if !errors.As(err, &got) || got.Code() != c.key {
			t.Errorf("%s: %v, want %s", name, err, c.key)
		}
	}
}

func TestNoRuleNoSession(t *testing.T) {
	g := &Registry{}
	if g.Active() || g.Begin() != nil {
		t.Fatal("an empty registry must cost a write nothing")
	}
}

type busy struct{}

func (busy) RunCheck(string, map[string]any, map[string]any, luarule.Limits) (luarule.Verdict, error) {
	return luarule.Verdict{}, luarule.ErrBusy
}

func (busy) Run(map[string]any, map[string]any, luarule.Limits) (luarule.Verdict, error) {
	return luarule.Verdict{}, luarule.ErrBusy
}

// A rule that was not started because of the others is not to blame: a strict one still refuses, but nothing is counted.
func TestBusyIsNotAnError(t *testing.T) {
	g := &Registry{}
	g.Set([]*Rule{{ID: "ok", Rules: Rules{Status: true}, Program: busy{}, Projects: map[string]bool{"infra": true}}})
	s := g.Begin().(*session)
	for range 2 * MaxFails {
		got, err := issue.Ask(context.Background(), &made{}, s, issue.Change{Event: "status", Task: 1, State: &issue.State{Project: "infra"},
			To: &workflow.WStatus{Key: "done"}})
		if err != nil || len(got) != 1 || got[0].Kind != issue.RuleBroken || !got[0].Strict || got[0].Reason.Key != "ev.ext.busy" {
			t.Fatalf("%+v %v", got, err)
		}
	}
	if len(s.report.Failures) != 0 || len(s.report.States) != 0 {
		t.Fatalf("counted: %+v", s.report)
	}
}

// A value of a wrong type is named by its key, not as broken JSON.
func TestManifestNamesTheKeyOfAWrongType(t *testing.T) {
	for key, value := range map[string]string{"id": "1", "name": "[]", "version": "1", "author": "{}", "description": "true", "points": `"rule.status"`} {
		m := map[string]json.RawMessage{"id": []byte(`"ab"`), "name": []byte(`"n"`), "version": []byte(`"1"`), "api": []byte("1")}
		m[key] = []byte(value)
		raw, _ := json.Marshal(m)
		err := (&Package{}).decode(raw)
		if err == nil || !strings.Contains(err.Error(), "manifest.json: "+key+" ") {
			t.Errorf("%s: %v", key, err)
		}
	}
}
