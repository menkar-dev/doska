package main

import (
	"strings"
	"testing"
)

// DOSKA-30: update_sprint и delete_sprint в MCP — те же правила, что у REST/UI.
func TestMCPUpdateAndDeleteSprint(t *testing.T) {
	srv := newTestServer(t)
	tool := func(name string, args map[string]any) (string, bool) {
		return toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
	}
	if txt, bad := tool("create_sprint", map[string]any{"name": "Альфа", "author": "claude-test"}); bad {
		t.Fatal(txt)
	}
	if txt, bad := tool("create_sprint", map[string]any{"name": "Бета", "author": "claude-test"}); bad {
		t.Fatal(txt)
	}

	// Успех: имя, цель, даты.
	txt, bad := tool("update_sprint", map[string]any{"sprint": "Альфа", "name": "Альфа 2", "goal": "цель",
		"start_date": "2026-12-01", "end_date": "2026-12-14", "author": "claude-test"})
	if bad || !strings.Contains(txt, `"name": "Альфа 2"`) || !strings.Contains(txt, `"goal": "цель"`) || !strings.Contains(txt, "2026-12-14") {
		t.Fatalf("update_sprint: %s", txt)
	}
	// Дубль имени отклоняется.
	if txt, bad = tool("update_sprint", map[string]any{"sprint": "Альфа 2", "name": "Бета", "author": "claude-test"}); !bad {
		t.Fatalf("дубль имени принят: %s", txt)
	}
	// author обязателен и не owner.
	for _, a := range []string{"", "owner", "владелец"} {
		if txt, bad = tool("update_sprint", map[string]any{"sprint": "Альфа 2", "goal": "x", "author": a}); !bad {
			t.Errorf("update_sprint с author %q принят: %s", a, txt)
		}
		if txt, bad = tool("delete_sprint", map[string]any{"sprint": "Бета", "author": a}); !bad {
			t.Errorf("delete_sprint с author %q принят: %s", a, txt)
		}
	}
	// state — не параметр: обхода запуска через update_sprint нет.
	if txt, bad = tool("update_sprint", map[string]any{"sprint": "Альфа 2", "state": "active", "author": "claude-test"}); !bad {
		if strings.Contains(txt, `"state": "active"`) {
			t.Fatalf("update_sprint запустил спринт: %s", txt)
		}
	}

	// Задачи не теряются при удалении.
	if txt, bad = tool("create_task", map[string]any{"project": "infra", "title": "Задача", "sprint": "Бета", "author": "claude-test"}); bad {
		t.Fatal(txt)
	}
	txt, bad = tool("delete_sprint", map[string]any{"sprint": "Бета", "author": "claude-test"})
	if !bad || !strings.Contains(txt, "confirm=1") {
		t.Fatalf("удаление без confirm: %v %s", bad, txt)
	}
	if txt, bad = tool("delete_sprint", map[string]any{"sprint": "Бета", "confirm": 1, "author": "claude-test"}); bad || !strings.Contains(txt, "deleted") {
		t.Fatalf("delete_sprint: %s", txt)
	}
	if txt, _ = tool("list_tasks", map[string]any{"project": "infra"}); !strings.Contains(txt, "Задача") || strings.Contains(txt, "Бета") {
		t.Fatalf("задача потерялась или осталась в спринте: %s", txt)
	}
	if txt, bad = tool("get_sprint", map[string]any{"sprint": "Бета"}); !bad {
		t.Fatalf("спринт остался: %s", txt)
	}

	// Активный и закрытый — отказ.
	if txt, bad = tool("start_sprint", map[string]any{"sprint": "Альфа 2", "author": "claude-test"}); bad {
		t.Fatal(txt)
	}
	if txt, bad = tool("delete_sprint", map[string]any{"sprint": "Альфа 2", "author": "claude-test"}); !bad {
		t.Fatalf("активный удалён: %s", txt)
	}
	if txt, bad = tool("complete_sprint", map[string]any{"sprint": "Альфа 2", "author": "claude-test"}); bad {
		t.Fatal(txt)
	}
	if txt, bad = tool("delete_sprint", map[string]any{"sprint": "Альфа 2", "author": "claude-test"}); !bad {
		t.Fatalf("закрытый удалён: %s", txt)
	}
	if txt, bad = tool("update_sprint", map[string]any{"sprint": "Альфа 2", "goal": "y", "author": "claude-test"}); !bad {
		t.Fatalf("закрытый изменён: %s", txt)
	}
}
