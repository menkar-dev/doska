package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

type journalRow struct{ key, args, text string }

func journalTexts(t *testing.T, db Querier, table string, lang string) []string {
	t.Helper()
	ctx := i18n.WithLang(context.Background(), lang)
	r := newRenderer(ctx, db)
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(key, ''), COALESCE(args, ''), text FROM `+table+` WHERE key IS NOT NULL ORDER BY id`)
	Must(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var x journalRow
		Must(t, rows.Scan(&x.key, &x.args, &x.text))
		out = append(out, r.text(x.key, x.args, x.text))
	}
	return out
}

func journalArgs(t *testing.T, db *sql.DB, table string, id int64) string {
	t.Helper()
	var a string
	Must(t, db.QueryRow(`SELECT args FROM `+table+` WHERE id = ?`, id).Scan(&a))
	return a
}

// Миграция №33: статусы в аргументах журнала и настроек — номером; рендер не меняется ни на байт; запись, чей статус
// не находится, остаётся с пометкой; повторный запуск ничего не меняет; после переименования ключа записи показывают новый.
func TestMigration33JournalStatusIDs(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v32.db")
	db := MigrateTo(t, path, 32)
	MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('p', 'p', 1, 'x')`)
	MustExec(t, db, `INSERT INTO tasks(id, title, status_id, project, rank, created_at, updated_at, assignee) VALUES
		(1, 'a', (SELECT id FROM workflow_statuses WHERE workflow_id = 1 AND key = 'todo'), 'p', 'a', 'x', 'x', '')`)
	chg := `[{"$":"f","v":"State"},{"$":"s","wf":1,"k":"todo","l":"To Do"},{"$":"s","wf":1,"k":"in_progress","l":"In Progress"},{"$":"p","a":[]}]`
	remap := `[{"$":"s","wf":0,"k":"todo","l":"Backlog"},{"$":"s","wf":1,"k":"done","l":"Done"},{"$":"k","k":"why.x"}]`
	stale := `[{"$":"s","wf":0,"k":"todo","l":"To Do"},{"$":"s","wf":1,"k":"done","l":"Done"},{"$":"k","k":"why.x"}]` // подпись прежняя: рендер сохранить нельзя
	ghost := `[{"$":"f","v":"State"},{"$":"s","wf":1,"k":"ghost","l":"Призрак"},{"$":"s","wf":1,"k":"done","l":"Done"},{"$":"p","a":[]}]`
	ins := func(key, args string) int64 {
		res, err := db.Exec(`INSERT INTO entries(task_id, kind, author, text, at, key, args) VALUES (1, 'event', 'a', 'запас', 'x', ?, ?)`, key, args)
		Must(t, err)
		id, _ := res.LastInsertId()
		return id
	}
	eChg, eRemap, eGhost := ins("ev.chg", chg), ins("ev.status_remap", remap), ins("ev.chg", ghost)
	eStale := ins("ev.status_remap", stale)
	ins("ev.chg", `[{"$":"f","v":"Title"},"a","b",{"$":"p","a":[]}]`) // без статусов — не трогается
	MustExec(t, db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (1, 'event', 'a', 'Статус: A → B', 'x')`)
	audit := `[{"$":"m","k":"au.wf_changed","a":["n",{"$":"m","k":"au.wf_status_renamed","a":["todo","a","b"]}]},""]`
	res, err := db.Exec(`INSERT INTO audit(at, author, subject, text, key, args) VALUES ('x', 'a', 'workflow:1', 'запас', 'au.wf_saved', ?)`, audit)
	Must(t, err)
	aID, _ := res.LastInsertId()
	var before [4][]string
	for i, c := range []struct{ table, lang string }{{"entries", "ru"}, {"entries", "en"}, {"audit", "ru"}, {"audit", "en"}} {
		before[i] = journalTexts(t, db, c.table, c.lang)
	}
	db.Close()

	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	Must(t, err)
	defer s.Close()

	for i, c := range []struct{ table, lang string }{{"entries", "ru"}, {"entries", "en"}, {"audit", "ru"}, {"audit", "en"}} {
		after := journalTexts(t, s.DB, c.table, c.lang)
		if strings.Join(after, "\x00") != strings.Join(before[i], "\x00") {
			t.Errorf("рендер %s/%s изменился:\n%q\n%q", c.table, c.lang, before[i], after)
		}
	}
	var todoID, inProgID int64
	Must(t, s.DB.QueryRow(`SELECT id FROM workflow_statuses WHERE workflow_id = 1 AND key = 'todo'`).Scan(&todoID))
	Must(t, s.DB.QueryRow(`SELECT id FROM workflow_statuses WHERE workflow_id = 1 AND key = 'in_progress'`).Scan(&inProgID))

	var got []any
	Must(t, json.Unmarshal([]byte(journalArgs(t, s.DB, "entries", eChg)), &got))
	if st := got[1].(map[string]any); int64(st["id"].(float64)) != todoID || st["k"] != "todo" {
		t.Errorf("статус не переведён: %v", st)
	}
	Must(t, json.Unmarshal([]byte(journalArgs(t, s.DB, "entries", eRemap)), &got))
	if st := got[0].(map[string]any); int64(st["id"].(float64)) != todoID || int64(st["wf"].(float64)) != 1 {
		t.Errorf("статус без процесса не найден по проекту задачи: %v", st)
	}
	Must(t, json.Unmarshal([]byte(journalArgs(t, s.DB, "entries", eStale)), &got))
	if st := got[0].(map[string]any); st["id"] != nil || st["u"] == nil || st["l"] != "To Do" {
		t.Errorf("статус с прежней подписью без процесса переведён: %v", st)
	}
	Must(t, json.Unmarshal([]byte(journalArgs(t, s.DB, "entries", eGhost)), &got))
	if st := got[1].(map[string]any); st["id"] != nil || st["u"] == nil || st["k"] != "ghost" || st["l"] != "Призрак" {
		t.Errorf("ненайденный статус: %v", st)
	}
	if a := journalArgs(t, s.DB, "audit", aID); !strings.Contains(a, `"$":"sk"`) || !strings.Contains(a, `"id":`) {
		t.Errorf("аудит: %s", a)
	}

	// Повторный запуск ничего не меняет.
	tx, err := s.DB.Begin()
	Must(t, err)
	st, err := journalStatusIDs(sqlRunner{context.Background(), tx})
	Must(t, err)
	Must(t, tx.Rollback())
	if st.Changed != 0 || st.Rows != 4 || st.Done != 6 || st.Left != 2 {
		t.Errorf("повторный запуск: %+v", st)
	}

	// Переименование ключа: переведённая запись показывает новый, непереведённая — как записана.
	MustExec(t, s.DB, `PRAGMA foreign_keys = OFF`)
	MustExec(t, s.DB, `UPDATE workflow_statuses SET key = 'planned', label = 'Запланировано' WHERE id = ?`, todoID)
	r := newRenderer(i18n.WithLang(context.Background(), "ru"), s.DB)
	if txt := r.text("ev.chg", journalArgs(t, s.DB, "entries", eChg), "запас"); !strings.Contains(txt, "Запланировано") {
		t.Errorf("запись не показывает новую подпись: %q", txt)
	}
	if txt := r.text("ev.chg", journalArgs(t, s.DB, "entries", eGhost), "запас"); !strings.Contains(txt, "Призрак") {
		t.Errorf("непереведённая запись потеряла текст: %q", txt)
	}
	if txt := r.text("au.wf_saved", journalArgs(t, s.DB, "audit", aID), "запас"); !strings.Contains(txt, "planned") {
		t.Errorf("аудит не показывает новый ключ: %q", txt)
	}
}

// Новое событие записывает статус номером; ключ при чтении берётся у статуса.
func TestEventWritesStatusID(t *testing.T) {
	s, err := OpenMem(t, 0)
	Must(t, err)
	defer s.Close()
	ctx := context.Background()
	tk, err := s.Create(ctx, NewTask{Title: "A", Author: "t"})
	Must(t, err)
	st := "in_progress"
	_, err = s.Update(ctx, tk.ID, Patch{Status: &st, Author: "t"})
	Must(t, err)
	var args string
	Must(t, s.DB.QueryRow(`SELECT args FROM entries WHERE task_id = ? AND key = 'ev.chg' ORDER BY id DESC LIMIT 1`, tk.ID).Scan(&args))
	if want := taskStatusID(t, s, tk.ID); !strings.Contains(args, `"id":`+itoa(want)) {
		t.Errorf("статус записан не номером: %s (ждали id %d)", args, want)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }
