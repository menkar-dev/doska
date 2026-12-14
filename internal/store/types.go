package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Типы задач и ключи проекта (TSK-12). Иерархия: у эпика нет родителя, у subtask нет
// детей и её родитель — не эпик. Номер ключа выдаётся из projects.next_seq и не
// переиспользуется; прежний ключ после переноса остаётся в task_keys, чтобы ссылки
// находили задачу.

// Типы и их подписи живут в internal/issue: их читают и правила правки.
type TaskType = issue.TaskType

var TaskTypes = issue.TaskTypes

// TypeNameLang — подпись типа на языке lang; незнакомый ключ возвращается как есть.
func TypeNameLang(lang, t string) string { return issue.TypeName(lang, t) }

func NormType(v string) (string, error) { return issue.NormType(v) }

// typeStyle — как рисуется иконка типа: цвет плашки и содержимое SVG поверх неё (белым).
// Одна таблица вместо цепочки eq в шаблоне и CSS-классов на каждый тип.
type typeStyleRow struct{ Color, Body string }

var typeStyle = map[string]typeStyleRow{
	"task":    {"#3d7be6", `<path d="M4 5h6M4 7.5h6M4 10h3.5" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/>`},
	"bug":     {"#d9443a", `<circle cx="7" cy="7" r="3.2" fill="#fff"/>`},
	"story":   {"#2f9e6a", `<path d="M4.5 3.5h5v7.5L7 9.2l-2.5 1.8z" fill="#fff"/>`},
	"epic":    {"#8146d8", `<path d="M8 2.5 4 8h3l-1 3.5L10 6H7z" fill="#fff"/>`},
	"subtask": {"#3b93cf", `<rect x="3" y="3" width="5" height="5" rx="1" fill="none" stroke="#fff" stroke-width="1.3"/><rect x="6" y="6" width="5" height="5" rx="1" fill="#fff"/>`},
}

// typeStyleOf — строка таблицы для типа; незнакомый тип рисуется как task.
func typeStyleOf(t string) typeStyleRow {
	if st, ok := typeStyle[t]; ok {
		return st
	}
	return typeStyle["task"]
}

// TypeColor — цвет иконки типа (для --ti).
func TypeColor(t string) string { return typeStyleOf(t).Color }

// TypeIcon — SVG иконки типа. Содержимое из таблицы выше, не из ввода: HTML доверенный.
func TypeIcon(t string) template.HTML {
	return template.HTML(`<svg viewBox="0 0 14 14" aria-hidden="true"><rect width="14" height="14" rx="3"/>` + typeStyleOf(t).Body + `</svg>`)
}

func TypeLabel(t string) string { return TypeNameLang(i18n.DefaultLng, t) }

var reKey = issue.KeyRe

func taskKey(prefix string, seq *int64) string {
	if prefix == "" || seq == nil {
		return ""
	}
	return prefix + "-" + strconv.FormatInt(*seq, 10)
}

// labelMax — сколько символов названия попадает в подпись задачи.
const labelMax = 60

// ShortTitle обрезает название по рунам, добавляя «…».
func ShortTitle(t string) string {
	r := []rune(strings.TrimSpace(t))
	if len(r) <= labelMax {
		return string(r)
	}
	return strings.TrimSpace(string(r[:labelMax-1])) + "…"
}

// TaskInfo — ключ и полное название задачи; ok=false, если задачи нет.
func TaskInfo(ctx context.Context, q Querier, id int64) (key, title string, ok bool) {
	var prefix sql.NullString
	var seq sql.NullInt64
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(p.prefix, ''), t.seq, t.title FROM tasks t
		LEFT JOIN projects p ON p.key = t.project WHERE t.id = ?`, id).Scan(&prefix, &seq, &title); err != nil {
		return "", "", false
	}
	if seq.Valid {
		key = taskKey(prefix.String, &seq.Int64)
	}
	return key, title, true
}

// taskLabel — как задача называется людям: «DOSKA-123 «Название»» (название
// обрезано). Номер голым остаётся, только если задачи уже нет.
func taskLabel(ctx context.Context, q Querier, id int64) string {
	key, title, ok := TaskInfo(ctx, q, id)
	if !ok {
		return "#" + strconv.FormatInt(id, 10)
	}
	if key == "" {
		key = "#" + strconv.FormatInt(id, 10)
	}
	return key + " «" + ShortTitle(title) + "»"
}

// labelList — taskLabel через запятую.
func labelList(ctx context.Context, q Querier, ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = taskLabel(ctx, q, id)
	}
	return strings.Join(parts, ", ")
}

// ResolveRef — номер задачи по «12», «#12» или ключу «TSK-12» (в том числе
// прежнему, до переноса или смены префикса).
func ResolveRef(ctx context.Context, q Querier, ref string) (int64, error) {
	return issue.ResolveRef(ctx, refReads(q), ref)
}

// Resolve — то же для REST и MCP.
func (s *Store) Resolve(ctx context.Context, ref string) (int64, error) {
	id, err := ResolveRef(ctx, s.DB, ref)
	if err != nil || PrincipalOf(ctx) == nil {
		return id, err
	}
	if s.CanSeeTask(ctx, id) != nil { // тот же отказ, что у несуществующего: существование не выдаётся
		if n, perr := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "#")), 10, 64); perr == nil && n == id {
			return id, nil // номер: дальше «issue #N», как у несуществующего
		}
		return 0, i18n.NotFound("err.nf.issue_key", NormKeyRef(ref))
	}
	return id, nil
}

// NormKeyRef — ключ в том же виде, что в отказе resolveRef для несуществующей задачи (TSK-012 → TSK-12).
func NormKeyRef(ref string) string { return issue.NormKeyRef(ref) }

// ResolveAny — номер из значения JSON: число или строка (номер или ключ); nil и пустая строка — 0.
func (s *Store) ResolveAny(ctx context.Context, v any) (int64, error) {
	return issue.ResolveAny(v, func(ref string) (int64, error) { return s.Resolve(ctx, ref) })
}

// nextSeq выдаёт следующий номер задачи в проекте. Пустой проект — без номера.
func nextSeq(ctx context.Context, tx *sql.Tx, project string) (*int64, error) {
	if project == "" {
		return nil, nil
	}
	var n int64
	if err := tx.QueryRowContext(ctx, `SELECT next_seq FROM projects WHERE key = ?`, project).Scan(&n); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET next_seq = ? WHERE key = ?`, n+1, project); err != nil {
		return nil, err
	}
	return &n, nil
}

// rememberKey кладёт ключ в task_keys, чтобы он находил задачу и после смены.
func rememberKey(ctx context.Context, tx *sql.Tx, key string, id int64) error {
	if key == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO task_keys(key, task_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, key, id)
	return err
}

// defaultChildType — тип новой задачи, заведённой с родителем: в эпике —
// задача, под задачей — подзадача.
func defaultChildType(ctx context.Context, tx *sql.Tx, parent int64) (string, error) {
	if parent == 0 {
		return "task", nil
	}
	var pt string
	err := tx.QueryRowContext(ctx, `SELECT type FROM tasks WHERE id = ?`, parent).Scan(&pt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", taskNotFound(parent)
	}
	if err != nil {
		return "", err
	}
	if pt == "epic" {
		return "task", nil
	}
	return "subtask", nil
}

// backfillTypesAndKeys — данные к миграции №5: эпик — задача с подзадачами, названная эпиком
// (метка или заголовок «Эпик…»/«Э<цифра>…»).
func backfillTypesAndKeys(ctx context.Context, tx *sql.Tx) error {
	const hasKids = `EXISTS (SELECT 1 FROM task_links k WHERE k.kind = 'parent' AND k.src = tasks.id)`
	const hasParent = `EXISTS (SELECT 1 FROM task_links k WHERE k.kind = 'parent' AND k.dst = tasks.id)`
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET type = 'epic' WHERE `+hasKids+` AND NOT `+hasParent+`
		AND (EXISTS (SELECT 1 FROM task_tags g WHERE g.task_id = tasks.id AND g.tag IN ('epic', 'эпик'))
			OR title LIKE 'Эпик%' OR title GLOB 'Э[0-9]*')`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET type = 'subtask' WHERE NOT `+hasKids+`
		AND EXISTS (SELECT 1 FROM task_links k JOIN tasks p ON p.id = k.src
			WHERE k.kind = 'parent' AND k.dst = tasks.id AND p.type <> 'epic')`); err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx, `SELECT key FROM projects ORDER BY created_at, key`)
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, k)
	}
	rows.Close()
	sort.Strings(keys)
	taken := map[string]bool{}
	var prefixes []string
	for _, k := range keys {
		p := issue.DerivePrefix(k, taken)
		prefixes = append(prefixes, k+"="+p)
		if _, err := tx.ExecContext(ctx, `UPDATE projects SET prefix = ? WHERE key = ?`, p, k); err != nil {
			return err
		}
		ids, err := intList(ctx, tx, `SELECT id FROM tasks WHERE project = ? ORDER BY id`, k)
		if err != nil {
			return err
		}
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE tasks SET seq = ? WHERE id = ?`, i+1, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE projects SET next_seq = ? WHERE key = ?`, len(ids)+1, k); err != nil {
			return err
		}
	}

	count := map[string]int{}
	rows, err = tx.QueryContext(ctx, `SELECT type, COUNT(*) FROM tasks GROUP BY type`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var t string
		var n int
		if err := rows.Scan(&t, &n); err != nil {
			rows.Close()
			return err
		}
		count[t] = n
	}
	rows.Close()
	text := fmt.Sprintf("Типы задач: эпиков %d, подзадач %d, задач %d (историй и багов при переносе нет). Префиксы ключей: %s",
		count["epic"], count["subtask"], count["task"], strings.Join(prefixes, ", "))
	_, err = tx.ExecContext(ctx, `INSERT INTO audit (at, author, subject, text)
		VALUES (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), 'миграция', 'schema:5', ?)`, text)
	return err
}

func intList(ctx context.Context, q Querier, query string, args ...any) ([]int64, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
