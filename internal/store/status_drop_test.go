package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func openV31(t *testing.T, setup func(db *sql.DB)) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "v31.db")
	db := MigrateTo(t, path, 31)
	setup(db)
	db.Close()
	return path, filepath.Join(dir, "backups")
}

type tableSchema struct{ indexes, triggers int }

func schemaCounts(t *testing.T, path, table string) tableSchema {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	Must(t, err)
	defer db.Close()
	var c tableSchema
	Must(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = ?`, table).Scan(&c.indexes))
	Must(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND tbl_name = ?`, table).Scan(&c.triggers))
	return c
}

// Миграция №32: tasks пересобрана без текстового статуса и без триггеров статуса и проекта, с настоящими внешними
// ключами; данные, индексы, остальные триггеры и ссылки на tasks на месте.
func TestMigration32RebuildsTasks(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite и файл базы")
	path, backups := openV31(t, func(db *sql.DB) {
		MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('p', 'p', 1, 'x'), ('q', 'q', 1, 'x')`)
		MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at, assignee) VALUES
			(1, 'a', 'todo', 'p', 'a', 'x', 'x', 'u'), (2, 'b', 'done', 'p', 'b', 'x', 'x', ''), (3, 'c', 'in_progress', 'q', 'c', 'x', 'x', '')`)
		MustExec(t, db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (1, 'comment', 'a', 'x', 'x')`)
		MustExec(t, db, `INSERT INTO task_links(kind, src, dst, created_at) VALUES ('blocks', 1, 2, 'x')`)
	})
	before := schemaCounts(t, path, "tasks")
	s, err := OpenFile(t, path, 0, backups)
	Must(t, err)
	defer s.Close()
	var n int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name = 'status'`).Scan(&n))
	if n != 0 {
		t.Fatal("текстовый status остался")
	}
	for _, name := range []string{"tasks_project_insert", "tasks_project_update", "tasks_status_id_ins", "tasks_status_id_upd", "projects_status_ids"} {
		Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND name = ?`, name).Scan(&n))
		if n != 0 {
			t.Errorf("триггер %s остался", name)
		}
	}
	after := schemaCounts(t, path, "tasks")
	if after.triggers != before.triggers-4 || after.indexes != before.indexes-1 {
		t.Errorf("триггеров на tasks %d → %d (ждали −4), индексов %d → %d (ждали −1: tasks_status)",
			before.triggers, after.triggers, before.indexes, after.indexes)
	}
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_list('tasks') WHERE ("from" = 'project' AND "table" = 'projects' AND "to" = 'key')
		OR ("from" = 'status_id' AND "table" = 'workflow_statuses' AND "to" = 'id')`).Scan(&n))
	if n != 2 {
		t.Errorf("внешних ключей project/status_id: %d, ждали 2", n)
	}
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name IN ('status_id', 'project') AND "notnull" = 1`).Scan(&n))
	if n != 2 {
		t.Errorf("NOT NULL на project и status_id: %d из 2", n)
	}
	rows, err := s.DB.Query(`PRAGMA foreign_key_check`)
	Must(t, err)
	if rows.Next() {
		t.Error("foreign_key_check не пуст")
	}
	rows.Close()
	var tasks, links, ent, good int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&tasks))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM task_links`).Scan(&links))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM entries`).Scan(&ent))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM task_state WHERE (task_id = 1 AND status_key = 'todo') OR (task_id = 2 AND status_key = 'done')
		OR (task_id = 3 AND status_key = 'in_progress')`).Scan(&good))
	if tasks != 3 || links != 1 || ent != 1 || good != 3 {
		t.Errorf("данные после №32: задач %d, связей %d, записей %d, верных статусов %d", tasks, links, ent, good)
	}
	// Оставшиеся триггеры на месте: исполнитель становится наблюдателем, проект с задачами не удаляется.
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND name IN ('watch_assignee_ins', 'projects_delete',
		'tasks_version_insert', 'tasks_start_due_ins', 'flow_rev_task_upd')`).Scan(&n))
	if n != 5 {
		t.Errorf("прочих триггеров на месте %d из 5", n)
	}
	if _, err := s.DB.Exec(`DELETE FROM projects WHERE key = 'p'`); err == nil {
		t.Error("проект с задачами удалён")
	}
}

// Задача в статусе чужого процесса — отказ №32 с понятным текстом, база остаётся на v31 и со своим текстовым статусом.
func TestMigration32RefusesForeignStatus(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite и файл базы")
	path, backups := openV31(t, func(db *sql.DB) {
		MustExec(t, db, `INSERT INTO workflows(id, name, created_at, updated_at) VALUES (9, 'Чужой', 'x', 'x')`)
		MustExec(t, db, `INSERT INTO workflow_statuses(workflow_id, key, label, category, pos) VALUES (9, 'zzz', 'Z', 'backlog', 0)`)
		MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('p', 'p', 1, 'x')`)
		MustExec(t, db, `INSERT INTO tasks(id, title, status, project, rank, created_at, updated_at) VALUES (7, 'a', 'todo', 'p', 'a', 'x', 'x')`)
		MustExec(t, db, `UPDATE tasks SET status_id = (SELECT id FROM workflow_statuses WHERE workflow_id = 9)`)
	})
	_, err := OpenFile(t, path, 0, backups)
	if err == nil || !strings.Contains(err.Error(), "миграция №32 отказана") || !strings.Contains(err.Error(), "[7]") {
		t.Fatalf("ждали отказ с id задачи, получили %v", err)
	}
	raw, err := sql.Open("sqlite", "file:"+path)
	Must(t, err)
	defer raw.Close()
	var v, n int
	Must(t, raw.QueryRow(`PRAGMA user_version`).Scan(&v))
	Must(t, raw.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name = 'status'`).Scan(&n))
	if v != 31 || n != 1 {
		t.Fatalf("база после отказа: v%d, колонка status %d — ждали v31 и 1", v, n)
	}
}
