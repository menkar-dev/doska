package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Типы задач и ключи проекта (TSK-12). Иерархия: у эпика нет родителя, у subtask нет
// детей и её родитель — не эпик. Номер ключа выдаётся из projects.next_seq и не
// переиспользуется; прежний ключ после переноса остаётся в task_keys, чтобы ссылки
// находили задачу.

// TaskType — тип задачи с подписью для интерфейса.
type TaskType struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// Подписи типов — из каталога (ключи type.<ключ>), на языке по умолчанию: второго списка
// подписей в коде нет. Для языка запроса — typeNameLang.
var TaskTypes = func() []TaskType {
	keys := []string{"task", "bug", "story", "epic", "subtask"}
	out := make([]TaskType, len(keys))
	for i, k := range keys {
		out[i] = TaskType{k, i18n.Tr(i18n.DefaultLng, "type."+k)}
	}
	return out
}()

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

// TypeNameLang — подпись типа на языке lang; незнакомый ключ возвращается как есть.
func TypeNameLang(lang, t string) string {
	if !validType(t) {
		return t
	}
	return i18n.Tr(lang, "type."+t)
}

func validType(t string) bool {
	for _, x := range TaskTypes {
		if x.Key == t {
			return true
		}
	}
	return false
}

func TypeLabel(t string) string { return TypeNameLang(i18n.DefaultLng, t) }

// NormType принимает ключ типа и русские подписи. Пусто — пусто: решает вызывающий.
func NormType(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "":
		return "", nil
	case "задача", "issue":
		return "task", nil
	case "баг", "ошибка", "defect":
		return "bug", nil
	case "история", "user story", "userstory":
		return "story", nil
	case "эпик":
		return "epic", nil
	case "подзадача", "sub-task", "sub_task":
		return "subtask", nil
	}
	if validType(v) {
		return v, nil
	}
	return "", i18n.Invalid("err.type.unknown", v)
}

var (
	rePrefix = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	reKey    = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{1,9})-([0-9]+)$`)
)

func taskKey(prefix string, seq *int64) string {
	if prefix == "" || seq == nil {
		return ""
	}
	return prefix + "-" + strconv.FormatInt(*seq, 10)
}

// derivePrefix придумывает префикс из ключа проекта: из нескольких слов —
// первые буквы (parent-app → PA), из одного — первая буква и следующие
// согласные (taskboard → TSK), иначе первые три буквы. Занятый — с цифрой.
func derivePrefix(projectKey string, taken map[string]bool) string {
	words := strings.FieldsFunc(strings.ToUpper(projectKey), func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
	var p string
	switch {
	case len(words) == 0:
		p = "PR"
	case len(words) > 1:
		for _, w := range words {
			if len(p) < 4 && w[0] >= 'A' && w[0] <= 'Z' {
				p += w[:1]
			}
		}
	default:
		w := words[0]
		if w[0] >= 'A' && w[0] <= 'Z' {
			p = w[:1]
			for _, c := range w[1:] {
				if len(p) == 3 {
					break
				}
				if c >= 'B' && c <= 'Z' && !strings.ContainsRune("EIOUY", c) {
					p += string(c)
				}
			}
			if len(p) < 3 {
				p = w[:min(3, len(w))]
			}
		}
	}
	if len(p) < 2 || !rePrefix.MatchString(p) {
		p = "PR" + p
		p = strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, p)
		if len(p) > 6 {
			p = p[:6]
		}
	}
	base, out := p, p
	for i := 2; taken[out]; i++ {
		out = base + strconv.Itoa(i)
	}
	taken[out] = true
	return out
}

// normPrefix — префикс от пользователя: заглавные латинские буквы и цифры,
// 2–10 символов, с буквы.
func normPrefix(v string) (string, error) {
	v = strings.ToUpper(strings.TrimSpace(v))
	if !rePrefix.MatchString(v) {
		return "", i18n.Invalid("err.type.prefix", v)
	}
	return v, nil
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
func TaskInfo(q Querier, id int64) (key, title string, ok bool) {
	var prefix sql.NullString
	var seq sql.NullInt64
	if err := q.QueryRow(`SELECT COALESCE(p.prefix, ''), t.seq, t.title FROM tasks t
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
func taskLabel(q Querier, id int64) string {
	key, title, ok := TaskInfo(q, id)
	if !ok {
		return "#" + strconv.FormatInt(id, 10)
	}
	if key == "" {
		key = "#" + strconv.FormatInt(id, 10)
	}
	return key + " «" + ShortTitle(title) + "»"
}

// labelList — taskLabel через запятую.
func labelList(q Querier, ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = taskLabel(q, id)
	}
	return strings.Join(parts, ", ")
}

// ResolveRef — номер задачи по «12», «#12» или ключу «TSK-12» (в том числе
// прежнему, до переноса или смены префикса).
func ResolveRef(q Querier, ref string) (int64, error) {
	ref = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "#"))
	if ref == "" {
		return 0, i18n.Invalid("err.ref.empty")
	}
	if n, err := strconv.ParseInt(ref, 10, 64); err == nil {
		if n <= 0 {
			return 0, i18n.Invalid("err.ref.number", n)
		}
		return n, nil
	}
	m := reKey.FindStringSubmatch(ref)
	if m == nil {
		return 0, i18n.Invalid("err.ref.bad", ref)
	}
	// Ключ собирается из разобранного числа: TSK-012 — это TSK-12.
	seq, perr := strconv.ParseInt(m[2], 10, 64)
	if perr != nil || seq <= 0 {
		return 0, i18n.Invalid("err.ref.key_number", ref)
	}
	key := strings.ToUpper(m[1]) + "-" + strconv.FormatInt(seq, 10)
	var id int64
	err := q.QueryRow(`SELECT t.id FROM tasks t JOIN projects p ON p.key = t.project
		WHERE p.prefix = ? AND t.seq = ?`, strings.ToUpper(m[1]), seq).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	err = q.QueryRow(`SELECT task_id FROM task_keys WHERE key = ?`, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, i18n.NotFound("err.nf.issue_key", key)
	}
	return id, err
}

// Resolve — то же для REST и MCP.
func (s *Store) Resolve(ctx context.Context, ref string) (int64, error) {
	id, err := ResolveRef(s.DB, ref)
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
func NormKeyRef(ref string) string {
	ref = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "#"))
	if m := reKey.FindStringSubmatch(ref); m != nil {
		if seq, err := strconv.ParseInt(m[2], 10, 64); err == nil {
			return strings.ToUpper(m[1]) + "-" + strconv.FormatInt(seq, 10)
		}
	}
	return strings.ToUpper(ref)
}

// ResolveAny — номер из значения JSON: число или строка (номер или ключ).
// nil и пустая строка — 0 (не задано).
func (s *Store) ResolveAny(ctx context.Context, v any) (int64, error) {
	switch x := v.(type) {
	case nil:
		return 0, nil
	case float64:
		if x != float64(int64(x)) || x < 0 {
			return 0, i18n.Invalid("err.ref.number_any", x)
		}
		return int64(x), nil
	case int64:
		return x, nil
	case int:
		return int64(x), nil
	case json.Number:
		return s.Resolve(ctx, x.String())
	case string:
		if strings.TrimSpace(x) == "" {
			return 0, nil
		}
		return s.Resolve(ctx, x)
	}
	return 0, i18n.Invalid("err.ref.type", v)
}

// nextSeq выдаёт следующий номер задачи в проекте. Пустой проект — без номера.
func nextSeq(tx *sql.Tx, project string) (*int64, error) {
	if project == "" {
		return nil, nil
	}
	var n int64
	if err := tx.QueryRow(`SELECT next_seq FROM projects WHERE key = ?`, project).Scan(&n); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE projects SET next_seq = ? WHERE key = ?`, n+1, project); err != nil {
		return nil, err
	}
	return &n, nil
}

// rememberKey кладёт ключ в task_keys, чтобы он находил задачу и после смены.
func rememberKey(tx *sql.Tx, key string, id int64) error {
	if key == "" {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO task_keys(key, task_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, key, id)
	return err
}

// typeConflict проверяет правила типа для задачи id и её ближайших соседей по
// иерархии. Вызывается после записи, внутри той же транзакции: отказ откатывает
// всё.
func typeConflict(tx *sql.Tx, id int64) error {
	var typ string
	if err := tx.QueryRow(`SELECT type FROM tasks WHERE id = ?`, id).Scan(&typ); err != nil {
		return err
	}
	var parent int64
	var ptype string
	err := tx.QueryRow(`SELECT p.id, p.type FROM task_links l JOIN tasks p ON p.id = l.src
		WHERE l.kind = 'parent' AND l.dst = ?`, id).Scan(&parent, &ptype)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	kids := map[string][]int64{}
	rows, err := tx.Query(`SELECT c.id, c.type FROM task_links l JOIN tasks c ON c.id = l.dst
		WHERE l.kind = 'parent' AND l.src = ? ORDER BY c.id`, id)
	if err != nil {
		return err
	}
	n := 0
	for rows.Next() {
		var cid int64
		var ct string
		if err := rows.Scan(&cid, &ct); err != nil {
			rows.Close()
			return err
		}
		kids[ct] = append(kids[ct], cid)
		n++
	}
	rows.Close()
	switch typ {
	case "epic":
		if parent != 0 {
			return i18n.Invalid("err.type.epic_parent", taskLabel(tx, id), taskLabel(tx, parent))
		}
		if len(kids["subtask"]) > 0 {
			return i18n.Invalid("err.type.epic_subtasks", taskLabel(tx, id), labelList(tx, kids["subtask"]))
		}
	case "subtask":
		if n > 0 {
			return i18n.Invalid("err.type.subtask_children", taskLabel(tx, id), n)
		}
		if ptype == "epic" {
			return i18n.Invalid("err.type.subtask_epic_parent", taskLabel(tx, id), taskLabel(tx, parent))
		}
	}
	return nil
}

// defaultChildType — тип новой задачи, заведённой с родителем: в эпике —
// задача, под задачей — подзадача.
func defaultChildType(tx *sql.Tx, parent int64) (string, error) {
	if parent == 0 {
		return "task", nil
	}
	var pt string
	err := tx.QueryRow(`SELECT type FROM tasks WHERE id = ?`, parent).Scan(&pt)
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
func backfillTypesAndKeys(tx *sql.Tx) error {
	const hasKids = `EXISTS (SELECT 1 FROM task_links k WHERE k.kind = 'parent' AND k.src = tasks.id)`
	const hasParent = `EXISTS (SELECT 1 FROM task_links k WHERE k.kind = 'parent' AND k.dst = tasks.id)`
	if _, err := tx.Exec(`UPDATE tasks SET type = 'epic' WHERE ` + hasKids + ` AND NOT ` + hasParent + `
		AND (EXISTS (SELECT 1 FROM task_tags g WHERE g.task_id = tasks.id AND g.tag IN ('epic', 'эпик'))
			OR title LIKE 'Эпик%' OR title GLOB 'Э[0-9]*')`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tasks SET type = 'subtask' WHERE NOT ` + hasKids + `
		AND EXISTS (SELECT 1 FROM task_links k JOIN tasks p ON p.id = k.src
			WHERE k.kind = 'parent' AND k.dst = tasks.id AND p.type <> 'epic')`); err != nil {
		return err
	}

	rows, err := tx.Query(`SELECT key FROM projects ORDER BY created_at, key`)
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
		p := derivePrefix(k, taken)
		prefixes = append(prefixes, k+"="+p)
		if _, err := tx.Exec(`UPDATE projects SET prefix = ? WHERE key = ?`, p, k); err != nil {
			return err
		}
		ids, err := intList(tx, `SELECT id FROM tasks WHERE project = ? ORDER BY id`, k)
		if err != nil {
			return err
		}
		for i, id := range ids {
			if _, err := tx.Exec(`UPDATE tasks SET seq = ? WHERE id = ?`, i+1, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE projects SET next_seq = ? WHERE key = ?`, len(ids)+1, k); err != nil {
			return err
		}
	}

	count := map[string]int{}
	rows, err = tx.Query(`SELECT type, COUNT(*) FROM tasks GROUP BY type`)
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
	_, err = tx.Exec(`INSERT INTO audit (at, author, subject, text)
		VALUES (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), 'миграция', 'schema:5', ?)`, text)
	return err
}

func intList(q Querier, query string, args ...any) ([]int64, error) {
	rows, err := q.Query(query, args...)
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
