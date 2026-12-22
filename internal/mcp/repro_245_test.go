package mcp

import (
	"os"
	"strings"
	"testing"
)

// DOSKA-245 через MCP под участником: подсказки отказа чисты (DOSKA-207), статусы и фильтры — нет.

func TestJQLHintsNameOnlyVisibleDOSKA245(t *testing.T) {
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

func TestReproStatusAndFilterLeaksDOSKA245(t *testing.T) {
	if os.Getenv("DOSKA_REPRO") == "" {
		t.Skip("DOSKA-245 не исправлена; воспроизвести: DOSKA_REPRO=1")
	}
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
