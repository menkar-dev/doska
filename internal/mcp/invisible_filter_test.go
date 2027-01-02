package mcp

import (
	"strings"
	"testing"
)

// Through MCP as a member, refusal hints, foreign statuses and filters reveal nothing invisible.

func TestJQLHintsNameOnlyVisible(t *testing.T) {
	w := invSeed(t, true)
	for _, jql := range []string{"project = nope", "status = nope"} {
		args := map[string]any{"jql": jql}
		if txt, bad := w.admin("search_tasks", args); !bad || !strings.Contains(txt, zqMark) {
			t.Errorf("%s: администратору подсказка полная: %s", jql, txt)
		}
		if txt, bad := w.member("search_tasks", args); !bad || strings.Contains(txt, zqMark) {
			t.Errorf("%s: участнику видно чужое: %s", jql, txt)
		}
	}
}

func TestStatusAndFilterLeaks(t *testing.T) {
	hid, clean := invSeed(t, true), invSeed(t, false)
	t.Run("list_filters показывает ключ чужого статуса", func(t *testing.T) {
		if txt, bad := hid.admin("save_filter", map[string]any{"name": "plain", "jql": "status = zqstate", "author": "seed"}); bad {
			t.Fatal(txt)
		}
		if txt, _ := hid.member("list_filters", map[string]any{}); strings.Contains(txt, "zqstate") {
			t.Errorf("участнику видно: %s", txt)
		}
	})
	t.Run("list_tasks различает чужой и несуществующий статус", func(t *testing.T) {
		args := map[string]any{"status": "zqstate"}
		got, gotBad := hid.member("list_tasks", args)
		want, wantBad := clean.member("list_tasks", args)
		if gotBad != wantBad || invNorm(got) != invNorm(want) {
			t.Errorf("с чужим: %s\nбез него: %s", got, want)
		}
	})
}
