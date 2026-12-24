package web

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// update_sprint и delete_sprint в MCP — те же правила, что у REST/UI.
func TestMCPUpdateAndDeleteSprint(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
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
	tool("update_sprint", map[string]any{"sprint": "Альфа 2", "state": "active", "author": "claude-test"})
	if txt, _ = tool("get_sprint", map[string]any{"sprint": "Альфа 2"}); !strings.Contains(txt, `"state": "planned"`) {
		t.Fatalf("update_sprint запустил спринт: %s", txt)
	}

	// Задачи не теряются при удалении.
	if txt, bad = tool("create_task", map[string]any{"project": "infra", "title": "Задача", "sprint": "Бета", "author": "claude-test"}); bad {
		t.Fatal(txt)
	}
	txt, bad = tool("delete_sprint", map[string]any{"sprint": "Бета", "author": "claude-test"})
	if !bad || !strings.Contains(txt, "confirm=1") {
		t.Fatalf("удаление без confirm: %v %s", bad, txt)
	}
	// Неверный confirm — отказ, ничего не удалено.
	if txt, bad = tool("delete_sprint", map[string]any{"sprint": "Бета", "confirm": 2, "author": "claude-test"}); !bad {
		t.Fatalf("неверный confirm принят: %s", txt)
	}
	if txt, bad = tool("get_sprint", map[string]any{"sprint": "Бета"}); bad {
		t.Fatalf("спринт удалён при неверном confirm: %s", txt)
	}
	// Слова-ссылки не годятся для удаления, спринт цел.
	for _, w := range []string{"next", "Next", "active", "current"} {
		if txt, bad = tool("delete_sprint", map[string]any{"sprint": w, "confirm": 1, "author": "claude-test"}); !bad {
			t.Fatalf("delete_sprint принял слово %q: %s", w, txt)
		}
	}
	if txt, bad = tool("get_sprint", map[string]any{"sprint": "Бета"}); bad {
		t.Fatalf("спринт удалён по слову-ссылке: %s", txt)
	}
	if txt, bad = tool("delete_sprint", map[string]any{"sprint": "Бета", "confirm": 1, "author": "claude-test"}); bad ||
		!strings.Contains(txt, `"name": "Бета"`) || !strings.Contains(txt, `"tasks_to_backlog": 1`) {
		t.Fatalf("delete_sprint: %s", txt)
	}
	// Журнал: событие на задаче и запись audit — от author.
	if txt, _ = tool("get_task", map[string]any{"id": "1", "verbose": true}); !strings.Contains(txt, "sprint deleted") || !strings.Contains(txt, `"author": "claude-test"`) {
		t.Fatalf("нет события в журнале задачи: %s", txt)
	}
	var n int
	st.DB.QueryRow(`SELECT COUNT(*) FROM audit WHERE author = ? AND text LIKE ?`, "claude-test", "%«Бета» deleted%").Scan(&n)
	if n != 1 {
		t.Fatalf("запись audit от author: %d", n)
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
