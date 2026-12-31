package extension

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

func withSettings(t *testing.T, script, settings string) (*Package, error) {
	t.Helper()
	m := `{"id":"ab","name":"n","version":"1","api":1,"settings":` + settings + `}`
	return Read(pack(t, entry{name: "manifest.json", text: m}, entry{name: "main.lua", text: script}))
}

func TestSettingsOfAManifest(t *testing.T) {
	p, err := withSettings(t, "doska.rule.status(function() end)", `[
		{"key":"max","title":{"en":"Most","ru":"Не больше"},"type":"number","default":8,"required":true},
		{"key":"who","title":"Who","type":"text","required":true},
		{"key":"on","title":"On","type":"boolean"},
		{"key":"mode","title":"Mode","type":"choice","options":["a","b"],"default":"b"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if p.Settings[0].Title.In("ru") != "Не больше" || p.Settings[0].Title.In("de") != "Most" || p.Settings[1].Title.In("ru") != "Who" {
		t.Error("titles")
	}
	got, missing := Effective(p.Settings, map[string]any{"mode": "gone", "max": "3", "on": true})
	want := map[string]any{"max": int64(8), "on": true, "mode": "b"}
	if missing != "who" || !maps.Equal(got, want) {
		t.Errorf("%v, missing %q", got, missing)
	}
	got, missing = Effective(p.Settings, map[string]any{"max": 2.5, "who": "alex", "mode": "a"})
	want = map[string]any{"max": 2.5, "who": "alex", "on": false, "mode": "a"}
	if missing != "" || !maps.Equal(got, want) {
		t.Errorf("%v, missing %q", got, missing)
	}
}

func TestSettingsRefused(t *testing.T) {
	for settings, code := range map[string]string{
		`{}`:                            "err.ext.manifest",
		`[{"title":"A","type":"text"}]`: "err.ext.manifest",
		`[{"key":"A b","title":"A","type":"text"}]`:                                     "err.ext.manifest",
		`[{"key":"a","title":"A","type":"text"},{"key":"a","title":"B","type":"text"}]`: "err.ext.manifest",
		`[{"key":"a","type":"text"}]`:                                                   "err.ext.setting",
		`[{"key":"a","title":{"ru":"А"},"type":"text"}]`:                                "err.ext.setting",
		`[{"key":"a","title":{"en":"A","xx":"A"},"type":"text"}]`:                       "err.ext.setting",
		`[{"key":"a","title":"A","type":"date"}]`:                                       "err.ext.setting_type",
		`[{"key":"a","title":"A","type":"text","secret":true}]`:                         "err.ext.setting_key",
		`[{"key":"a","title":"A","type":"text","default":1}]`:                           "err.ext.setting",
		`[{"key":"a","title":"A","type":"number","default":"1"}]`:                       "err.ext.setting",
		`[{"key":"a","title":"A","type":"boolean","default":"yes"}]`:                    "err.ext.setting",
		`[{"key":"a","title":"A","type":"choice"}]`:                                     "err.ext.setting",
		`[{"key":"a","title":"A","type":"choice","options":["x","x"]}]`:                 "err.ext.setting",
		`[{"key":"a","title":"A","type":"choice","options":["x"],"default":"y"}]`:       "err.ext.setting",
		`[{"key":"a","title":"A","type":"text","options":["x"]}]`:                       "err.ext.setting",
		`[` + strings.Repeat(`{},`, MaxSettings) + `{}]`:                                "err.ext.settings_many",
	} {
		_, err := withSettings(t, "doska.rule.status(function() end)", settings)
		var got i18n.Localized
		if !errors.As(err, &got) || got.Code() != code {
			t.Errorf("%s: %v, want %s", settings, err, code)
		}
	}
}

// The trial load at installation sees the defaults.
func TestSettingsAreThereWhileLoading(t *testing.T) {
	p, err := withSettings(t, "local twice = doska.settings.n * 2\ndoska.rule.status(function() return doska.warn(tostring(twice)) end)",
		`[{"key":"n","title":"N","type":"number","default":4}]`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Compile(); err != nil {
		t.Fatal(err)
	}
}
