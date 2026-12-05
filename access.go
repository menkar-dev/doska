package main

// Применение доступа (DOSKA-174) к запросам хранилища: принципал лежит в контексте
// (users.go), токен и внутренние вызовы без него видят всё.

import (
	"context"
	"database/sql"
	"net/http"
	"regexp"
	"fmt"
	"strings"
)

// visSQL — условие «проект в col виден»; пусто, если ограничений нет. Задача без проекта
// (NULL) не видна никому, кроме администратора.
func visSQL(ctx context.Context, col string) (string, []any) {
	keys := visibleProjects(ctx)
	if keys == nil {
		return "", nil
	}
	if len(keys) == 0 {
		return "1 = 0", nil
	}
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	return col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",") + ")", args
}

// projectOfTask — проект задачи для проверки доступа; ErrNotFound, если задачи нет.
func (s *Store) projectOfTask(ctx context.Context, id int64) (string, error) {
	var p sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT project FROM tasks WHERE id = ?`, id).Scan(&p); err != nil {
		if err == sql.ErrNoRows {
			return "", taskNotFound(id)
		}
		return "", err
	}
	return p.String, nil
}

// canSeeTask — задача существует и видна; для невидимой — тот же 404, что для несуществующей.
func (s *Store) canSeeTask(ctx context.Context, id int64) error {
	if principalOf(ctx) == nil {
		return nil
	}
	p, err := s.projectOfTask(ctx, id)
	if err != nil {
		return err
	}
	if !canSee(ctx, p) {
		return taskNotFound(id)
	}
	return nil
}

// canWriteTask — запись в задачу: невидимая 404, у viewer 403.
func (s *Store) canWriteTask(ctx context.Context, id int64) error {
	if principalOf(ctx) == nil {
		return nil
	}
	p, err := s.projectOfTask(ctx, id)
	if err != nil {
		return err
	}
	if !canSee(ctx, p) {
		return taskNotFound(id)
	}
	return requireWrite(ctx, p)
}

func hiddenProject(p string) error { return fmt.Errorf("%w: project %q", ErrNotFound, p) }

// whoFor — чьи уведомления и сводку показывать: вошедший пользователь видит только свои
// (владелец — под прежним именем «владелец»).
func whoFor(ctx context.Context, who string) string {
	if p := principalOf(ctx); p != nil && p.Name != ownerUser {
		return p.Name
	}
	return who
}

// taskVia — задача, к которой относится запись, вложение или списание; ErrNotFound, если нет.
// table — только литералы из этого файла.
func (s *Store) taskVia(ctx context.Context, table string, id int64) (int64, error) {
	var tid int64
	if err := s.db.QueryRowContext(ctx, `SELECT task_id FROM `+table+` WHERE id = ?`, id).Scan(&tid); err != nil {
		if err == sql.ErrNoRows {
			return 0, fmt.Errorf("%w: #%d", ErrNotFound, id)
		}
		return 0, err
	}
	return tid, nil
}

func (s *Store) seeVia(ctx context.Context, table string, id int64) error {
	if principalOf(ctx) == nil {
		return nil
	}
	tid, err := s.taskVia(ctx, table, id)
	if err != nil {
		return err
	}
	return s.canSeeTask(ctx, tid)
}

func (s *Store) writeVia(ctx context.Context, table string, id int64) error {
	if principalOf(ctx) == nil {
		return nil
	}
	tid, err := s.taskVia(ctx, table, id)
	if err != nil {
		return err
	}
	return s.canWriteTask(ctx, tid)
}

// writeIDs — запись во все перечисленные задачи; первая невидимая или read-only отклоняет всё.
func (s *Store) writeIDs(ctx context.Context, ids ...int64) error {
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if err := s.canWriteTask(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// canAnyAuthor — правит и стирает чужие записи только администратор в интерфейсе.
func canAnyAuthor(r *http.Request) bool { return authOf(r) != viaBearer && isAdmin(r.Context()) }

// hiddenKeyRe — ключ задачи с заголовком в тексте события: «блокирует TRC-1 «заголовок»».
var hiddenKeyRe = regexp.MustCompile(`\b([A-Z][A-Z0-9]*)-\d+ «`)

// redactLog убирает события, в тексте которых названа задача из невидимого проекта (связи,
// переносы): ключ и заголовок чужой задачи не должны пережить скрытие.
func (s *Store) redactLog(ctx context.Context, entries []Entry) []Entry {
	if principalOf(ctx) == nil || isAdmin(ctx) {
		return entries
	}
	rows, err := s.db.QueryContext(ctx, `SELECT key, COALESCE(prefix, '') FROM projects`)
	if err != nil {
		return entries
	}
	defer rows.Close()
	hidden := map[string]bool{}
	for rows.Next() {
		var k, pre string
		if rows.Scan(&k, &pre) == nil && pre != "" && !canSee(ctx, k) {
			hidden[pre] = true
		}
	}
	if len(hidden) == 0 {
		return entries
	}
	out := entries[:0:0]
	for _, e := range entries {
		drop := false
		if e.Kind == "event" {
			for _, m := range hiddenKeyRe.FindAllStringSubmatch(e.Text, -1) {
				drop = drop || hidden[m[1]]
			}
		}
		if !drop {
			out = append(out, e)
		}
	}
	return out
}
