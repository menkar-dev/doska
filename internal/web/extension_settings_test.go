package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func settingsZip(t *testing.T, version, settings string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, text := range map[string]string{
		"manifest.json": `{"id":"cap","name":"Cap","version":"` + version + `","api":1,"settings":` + settings + `}`,
		"main.lua": `doska.rule.status(function() local s = doska.settings
			return doska.refuse(tostring(s.who) .. "/" .. tostring(s.max) .. "/" .. tostring(s.mode)) end)`,
	} {
		f, err := w.Create(name)
		store.Must(t, err)
		f.Write([]byte(text))
	}
	store.Must(t, w.Close())
	return b.Bytes()
}

const capSettings = `[{"key":"who","title":{"en":"Who","ru":"Кто"},"type":"text","required":true},
	{"key":"max","title":"Most","type":"number","default":8},
	{"key":"mode","title":"Mode","type":"choice","options":["a","b"]}]`

func TestExtensionSettings(t *testing.T) {
	e := newExtEnv(t)
	e.owner.want(t, "POST", "/api/v1/extensions", map[string]any{"package": settingsZip(t, "1", capSettings)}, 200)
	const at = "/api/v1/projects/infra/extensions/cap"
	set := func(on bool, settings map[string]any, code int) string {
		t.Helper()
		return string(e.owner.want(t, "PUT", at, map[string]any{"on": on, "settings": settings}, code))
	}
	if got := set(true, nil, 400); !strings.Contains(got, "err.ext.setting_required") || !strings.Contains(got, "Who") {
		t.Errorf("without a required value: %s", got)
	}
	for _, wrong := range []map[string]any{{"nope": 1}, {"max": "3"}, {"mode": "c"}, {"who": 5}, {"who": strings.Repeat("x", 501)}} {
		if wrong["who"] == nil {
			wrong["who"] = "alex"
		}
		if got := set(true, wrong, 400); !strings.Contains(got, "err.ext.setting_") {
			t.Errorf("%v: %s", wrong, got)
		}
	}
	if n := e.count(t, `SELECT COUNT(*) FROM extension_settings`); n != 0 {
		t.Fatalf("a refused save stored %d values", n)
	}
	set(true, map[string]any{"who": `<b>al</b>`, "max": 3, "mode": "b"}, 200)
	id := e.card(t, "made up")
	if got := e.move(t, id, "ready", false, 400); !strings.Contains(got, `al</b>/3/b`) {
		t.Errorf("the rule saw %s", got)
	}
	// only what is sent changes, null goes back to the default
	set(true, map[string]any{"max": nil}, 200)
	if got := e.move(t, id, "ready", false, 400); !strings.Contains(got, "/8/b") {
		t.Errorf("after a reset: %s", got)
	}

	list := string(e.owner.want(t, "GET", "/api/v1/projects/infra/extensions", nil, 200))
	var seen struct {
		Extensions []struct {
			Settings []struct {
				Key            string
				Value, Default any
			}
		}
	}
	store.Must(t, json.Unmarshal([]byte(list), &seen))
	if len(seen.Extensions) != 1 || len(seen.Extensions[0].Settings) != 3 || seen.Extensions[0].Settings[1].Value != nil {
		t.Errorf("list: %s", list)
	}
	page := string(e.owner.want(t, "GET", "/settings/projects/infra", nil, 200))
	if !strings.Contains(page, `value="&lt;b&gt;al&lt;/b&gt;"`) || strings.Contains(page, "<b>al</b>") {
		t.Error("the value on the page is not escaped")
	}
	history := e.count(t, `SELECT COUNT(*) FROM audit WHERE key IN ('au.ext_setting', 'au.ext_setting_reset')`)
	if history != 4 {
		t.Errorf("%d lines of history, want 4", history)
	}

	// the shared token changes nothing; agents and members without the right are in TestExtensionVersionsAndRights
	body := map[string]any{"on": true, "settings": map[string]any{"who": "eve"}}
	if code, got := asAgent(t, e.srv, "PUT", at, body); code != 403 {
		t.Errorf("shared token: %d %s", code, got)
	}

	// without "on" the switch stays as it is
	e.owner.want(t, "PUT", at, map[string]any{"settings": map[string]any{"max": 4}}, 200)
	if n := e.count(t, `SELECT COUNT(*) FROM extension_projects`); n != 1 {
		t.Errorf("settings alone switched it off")
	}
	e.owner.want(t, "PUT", at, map[string]any{"on": false}, 200)
	e.owner.want(t, "PUT", at, map[string]any{"settings": map[string]any{"max": nil}}, 200)
	if n := e.count(t, `SELECT COUNT(*) FROM extension_projects`); n != 0 {
		t.Errorf("settings alone switched it on")
	}
	e.owner.want(t, "PUT", at, map[string]any{"on": true}, 200)

	// a new version keeps what still fits and asks for what is new
	newer := `[{"key":"who","title":"Who","type":"text"},{"key":"mode","title":"Mode","type":"choice","options":["x"],"default":"x"},
		{"key":"extra","title":"Extra","type":"text","required":true}]`
	for _, preview := range []bool{true, false} {
		got := string(e.owner.want(t, "POST", "/api/v1/extensions", map[string]any{"package": settingsZip(t, "2", newer), "preview": preview}, 200))
		if !strings.Contains(got, `"needs_settings":[{"project":"infra"`) {
			t.Errorf("preview %v does not name the project: %s", preview, got)
		}
	}
	for _, path := range []string{"/settings/workspace", "/settings/extensions/cap"} {
		if page := string(e.owner.want(t, "GET", path, nil, 200)); !strings.Contains(page, "Needs settings") || !strings.Contains(page, `/settings/projects/infra#extensions`) {
			t.Errorf("%s does not say that settings are needed", path)
		}
	}
	if got := e.move(t, id, "ready", false, 200); strings.Contains(got, "err.ext.refused") {
		t.Errorf("a rule with a setting missing was asked: %s", got)
	}
	if h := e.history(t, id); !strings.Contains(h, "extra") {
		t.Errorf("the issue does not say why: %s", h)
	}
	if n := e.count(t, `SELECT fails FROM extensions`); n != 0 {
		t.Errorf("counted as an error of the code: %d", n)
	}
	page = string(e.owner.want(t, "GET", "/settings/projects/infra", nil, 200))
	if !strings.Contains(page, "moves pass unchecked") {
		t.Error("the page does not ask to fill it in")
	}
	e.owner.want(t, "PUT", at, map[string]any{"strict": true}, 200)
	if page = string(e.owner.want(t, "GET", "/settings/projects/infra", nil, 200)); !strings.Contains(page, "moves are refused") {
		t.Error("the page does not say that moves are refused")
	}
	e.owner.want(t, "PUT", at, map[string]any{"strict": false}, 200)
	e.move(t, id, "todo", true, 200)
	set(true, map[string]any{"extra": "y"}, 200)
	if got := e.move(t, id, "ready", false, 400); !strings.Contains(got, "/nil/x") || !strings.Contains(got, "al") {
		t.Errorf("after the update: %s", got)
	}
	// and the former version finds its values again
	var former int
	store.Must(t, e.st.DB.QueryRow(`SELECT seq FROM extension_versions WHERE version = '1'`).Scan(&former))
	e.owner.want(t, "PUT", "/api/v1/extensions/cap", map[string]any{"version": strconv.Itoa(former)}, 200)
	if got := e.move(t, id, "ready", false, 400); !strings.Contains(got, "/8/b") {
		t.Errorf("back: %s", got)
	}
}
