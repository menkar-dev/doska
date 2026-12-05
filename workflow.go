package main

// Процессы (workflow), проекты и метки.
//
// Процесс — упорядоченный набор статусов и, по желанию, список разрешённых
// переходов «из → в» (пустой — переходы свободны). У статуса есть ключ
// (неизменный: переименование меняет только подпись, карточки не двигаются),
// подпись, цвет, WIP-лимит и категория — backlog / active / waiting / done /
// cancelled. Вся логика доски идёт по категории, а не по ключу: бэклог —
// категория backlog, доска — всё остальное, блокер снят — done или cancelled,
// архив и done_at — done или cancelled, новая задача — в первый backlog-статус.
//
// Проект — ключ, имя, цвет, процесс и отметка архива. Задача без проекта
// живёт по процессу по умолчанию («Стандартный»).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// category — категория статусов: ключ, подпись и цвет колонки общей доски.
type category struct{ Key, Label, Color string }

// Категории статусов. Порядок — порядок колонок общей доски.
// Подписи — из каталога (cat.<ключ>) на языке по умолчанию; второго списка в коде нет.
// Цвет — колонки общей доски, где колонки — категории (все проекты): у категории
// своего цвета в процессе нет, а без него колонка серая. Активная — цветом «В работе»,
// остальные — как их статусы в «Стандартном».
var categories = func() []category {
	rows := [][2]string{
		{"backlog", "#868e96"}, {"active", "#3b5bdb"}, {"waiting", "#b54708"},
		{"done", "#2b8a3e"}, {"cancelled", "#adb5bd"},
	}
	out := make([]category, len(rows))
	for i, r := range rows {
		out[i] = category{r[0], tr(defaultLng, "cat."+r[0]), r[1]}
	}
	return out
}()

func categoryColor(c string) string {
	for _, x := range categories {
		if x.Key == c {
			return x.Color
		}
	}
	return ""
}

// categoryViews — категории для клиентов (/api/meta, процесс): ключ, подпись на
// языке lang и цвет, в порядке колонок доски.
func categoryViews(lang string) []map[string]string {
	out := make([]map[string]string, len(categories))
	for i, c := range categories {
		out[i] = map[string]string{"key": c.Key, "label": tr(lang, "cat."+c.Key), "color": c.Color}
	}
	return out
}

func categoryLabel(c string) string {
	for _, x := range categories {
		if x.Key == c {
			return x.Label
		}
	}
	return c
}

func validCategory(c string) bool {
	for _, x := range categories {
		if x.Key == c {
			return true
		}
	}
	return false
}

// isClosed — категория закрытой задачи: блокером она больше не считается,
// done_at у неё проставлен, через ARCHIVE_DAYS она уходит в архив.
func isClosed(cat string) bool { return cat == "done" || cat == "cancelled" }

// WStatus — статус процесса.
type WStatus struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Color    string `json:"color"`
	Category string `json:"category"`
	WIP      *int   `json:"wip,omitempty"`
	// WaitsOwner — задача в этом статусе ждёт владельца (дашборд «ждут меня»).
	// Только у статусов категории waiting.
	WaitsOwner bool `json:"waits_owner,omitempty"`
	// Queue — очередь: задача взята в работу (спринт), но её ещё никто не
	// начал (To Do). Только у статусов категории active. Категория
	// у такого статуса — active (он стоит колонкой доски), но «в работе» он не
	// считается: дашборд и cumulative flow показывают его отдельно.
	Queue bool `json:"queue,omitempty"`
}

// Transition — разрешённый переход.
type Transition struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Workflow — процесс целиком. Transitions пуст — переходы свободны.
type Workflow struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	Default     bool         `json:"default"`
	Statuses    []WStatus    `json:"statuses"`
	Transitions []Transition `json:"transitions"`
	Projects    []string     `json:"projects"`
	UpdatedAt   string       `json:"updated_at"`
}

func (w *Workflow) Status(key string) *WStatus {
	for i := range w.Statuses {
		if w.Statuses[i].Key == key {
			return &w.Statuses[i]
		}
	}
	return nil
}

// Free — переходы не ограничены.
func (w *Workflow) Free() bool { return len(w.Transitions) == 0 }

func (w *Workflow) CanMove(from, to string) bool {
	if from == to || w.Free() {
		return true
	}
	for _, t := range w.Transitions {
		if t.From == from && t.To == to {
			return true
		}
	}
	return false
}

// AllowedFrom — статусы, в которые можно перейти из from (без него самого), в порядке процесса.
func (w *Workflow) AllowedFrom(from string) []WStatus {
	var out []WStatus
	for _, s := range w.Statuses {
		if s.Key != from && w.CanMove(from, s.Key) {
			out = append(out, s)
		}
	}
	return out
}

// FirstOf — первый статус категории или nil.
// reachesCategory — есть ли из from один разрешённый шаг в статус категории cat.
func (w *Workflow) reachesCategory(from, cat string) bool {
	for _, st := range w.AllowedFrom(from) {
		if st.Category == cat {
			return true
		}
	}
	return false
}

func (w *Workflow) FirstOf(cat string) *WStatus {
	for i := range w.Statuses {
		if w.Statuses[i].Category == cat {
			return &w.Statuses[i]
		}
	}
	return nil
}

// InitialStatus — статус, в который встаёт новая задача: первый статус
// категории backlog (F4). Шов под initial_status правил процесса (DOSKA-108).
func (w *Workflow) InitialStatus() *WStatus { return w.FirstOf("backlog") }

// InitialStatuses — все статусы, в которых задачу можно создать (категория
// backlog), в порядке процесса: для текста отказа.
func (w *Workflow) InitialStatuses() []WStatus {
	var out []WStatus
	for _, x := range w.Statuses {
		if x.Category == "backlog" {
			out = append(out, x)
		}
	}
	return out
}

// SprintEnterStatus — статус, в который встаёт задача из бэклога, получив
// спринт (F3): первый active со Queue (To Do), куда процесс пускает из from.
// Только очередь: работу правило не начинает. "" — такого статуса нет,
// статус остаётся как есть.
// Годится ли from (задача в бэклоге) — проверяет вызывающий.
func (w *Workflow) SprintEnterStatus(from string) string {
	for _, st := range w.Statuses {
		if st.Category == "active" && st.Queue && w.CanMove(from, st.Key) {
			return st.Key
		}
	}
	return ""
}

// SprintLeaveStatus — статус, в который уходит задача при снятии со спринта
// (F3): первый backlog, куда процесс пускает из from. Если прямого пути нет,
// hint — статус, из которого путь в бэклог есть («move it to X first»;
// сначала категории active, затем waiting); и ключ, и hint пусты — пути нет совсем.
// Годится ли from (задача не в бэклоге) — проверяет вызывающий.
func (w *Workflow) SprintLeaveStatus(from string) (key string, hint *WStatus) {
	for _, st := range w.Statuses {
		if st.Category == "backlog" && w.CanMove(from, st.Key) {
			return st.Key, nil
		}
	}
	for _, cat := range []string{"active", "waiting"} {
		for i, mid := range w.Statuses {
			if mid.Category != cat || mid.Key == from {
				continue
			}
			for _, st := range w.Statuses {
				if st.Category == "backlog" && w.CanMove(mid.Key, st.Key) {
					return "", &w.Statuses[i]
				}
			}
		}
	}
	return "", nil
}

// MapTo — куда по умолчанию попадает карточка из статуса from (чужого
// процесса или удаляемого): тот же ключ, если он есть, иначе первый статус
// той же категории, иначе первый бэклог.
func (w *Workflow) MapTo(from WStatus) string {
	if s := w.Status(from.Key); s != nil {
		return s.Key
	}
	if s := w.FirstOf(from.Category); s != nil {
		return s.Key
	}
	// Своей категории нет — ближайшая по смыслу: ожидание ↔ работа,
	// готово ↔ отменено, иначе бэклог.
	for _, c := range categoryFallback[from.Category] {
		if s := w.FirstOf(c); s != nil {
			return s.Key
		}
	}
	return w.Statuses[0].Key
}

var categoryFallback = map[string][]string{
	"backlog":   {"active", "waiting"},
	"active":    {"waiting", "backlog"},
	"waiting":   {"active", "backlog"},
	"done":      {"cancelled", "active", "backlog"},
	"cancelled": {"done", "backlog"},
}

// AllowedMap — для каждого статуса список, куда из него можно (для клиентов).
func (w *Workflow) AllowedMap() map[string][]string {
	m := map[string][]string{}
	for _, s := range w.Statuses {
		m[s.Key] = []string{}
		for _, t := range w.AllowedFrom(s.Key) {
			m[s.Key] = append(m[s.Key], t.Key)
		}
	}
	return m
}

func statusNames(ss []WStatus) string {
	if len(ss) == 0 {
		return "nowhere"
	}
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = fmt.Sprintf("«%s» (%s)", s.Label, s.Key)
	}
	return strings.Join(parts, ", ")
}

// transitionErr — отказ с перечнем разрешённого: агенту и интерфейсу сразу
// видно, куда можно.
func (w *Workflow) transitionErr(from, to string) error {
	fl, tl := from, to
	if s := w.Status(from); s != nil {
		fl = s.Label
	}
	if s := w.Status(to); s != nil {
		tl = s.Label
	}
	return invalid("workflow \"%s\" does not allow the transition \"%s\" → \"%s\"; from \"%s\" allowed: %s",
		fl, tl, w.Name, fl, statusNames(w.AllowedFrom(from)))
}

// unknownStatusErr — статуса нет в процессе: перечисляем, какие есть.
func (w *Workflow) unknownStatusErr(key string) error {
	return invalid("status %q is not in workflow \"%s\"; existing: %s (see get_workflow)", key, w.Name, statusNames(w.Statuses))
}

// querier — общее у *sql.DB и *sql.Tx для чтения.
type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

func loadWorkflow(q querier, id int64) (*Workflow, error) {
	w := &Workflow{ID: id, Statuses: []WStatus{}, Transitions: []Transition{}, Projects: []string{}}
	var def bool
	err := q.QueryRow(`SELECT name, is_default, updated_at FROM workflows WHERE id = ?`, id).Scan(&w.Name, &def, &w.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, notFound("workflow #%d", id)
	}
	if err != nil {
		return nil, err
	}
	w.Default = def
	rows, err := q.Query(`SELECT key, label, color, category, wip, waits_owner, queue FROM workflow_statuses WHERE workflow_id = ? ORDER BY pos`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s WStatus
		var wip sql.NullInt64
		if err := rows.Scan(&s.Key, &s.Label, &s.Color, &s.Category, &wip, &s.WaitsOwner, &s.Queue); err != nil {
			rows.Close()
			return nil, err
		}
		if wip.Valid {
			v := int(wip.Int64)
			s.WIP = &v
		}
		w.Statuses = append(w.Statuses, s)
	}
	rows.Close()
	rows, err = q.Query(`SELECT t.from_key, t.to_key FROM workflow_transitions t
		JOIN workflow_statuses a ON a.workflow_id = t.workflow_id AND a.key = t.from_key
		JOIN workflow_statuses b ON b.workflow_id = t.workflow_id AND b.key = t.to_key
		WHERE t.workflow_id = ? ORDER BY a.pos, b.pos`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t Transition
		if err := rows.Scan(&t.From, &t.To); err != nil {
			rows.Close()
			return nil, err
		}
		w.Transitions = append(w.Transitions, t)
	}
	rows.Close()
	rows, err = q.Query(`SELECT key FROM projects WHERE workflow_id = ? ORDER BY key`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		w.Projects = append(w.Projects, k)
	}
	return w, rows.Err()
}

func defaultWorkflowID(q querier) (int64, error) {
	var id int64
	err := q.QueryRow(`SELECT id FROM workflows WHERE is_default`).Scan(&id)
	return id, err
}

// workflowOf — процесс проекта ("" — без проекта: процесс по умолчанию).
func workflowOf(q querier, project string) (*Workflow, error) {
	var id int64
	var err error
	if project == "" {
		id, err = defaultWorkflowID(q)
	} else {
		err = q.QueryRow(`SELECT workflow_id FROM projects WHERE key = ?`, project).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, notFound("project %q", project)
		}
	}
	if err != nil {
		return nil, err
	}
	return loadWorkflow(q, id)
}

func notFound(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrNotFound, fmt.Sprintf(format, a...))
}

// ---------- проекты ----------

type Project struct {
	Key        string `json:"key"`
	Prefix     string `json:"prefix"` // префикс ключей задач: TSK → TSK-12
	Name       string `json:"name"`
	Color      string `json:"color"`
	WorkflowID int64  `json:"workflow_id"`
	Workflow   string `json:"workflow"`
	Archived   bool   `json:"archived"`
	ArchivedAt string `json:"archived_at,omitempty"`
	Open       int    `json:"open_tasks"`
	Total      int    `json:"tasks"`
}

func (s *Store) Projects(ctx context.Context, includeArchived bool) ([]*Project, error) {
	q := `SELECT p.key, COALESCE(p.prefix, ''), p.name, p.color, p.workflow_id, w.name, p.archived_at,
			(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
				WHERE t.project = p.key AND st.category NOT IN ('done', 'cancelled')),
			(SELECT COUNT(*) FROM tasks t WHERE t.project = p.key)
		FROM projects p JOIN workflows w ON w.id = p.workflow_id`
	if !includeArchived {
		q += ` WHERE p.archived_at IS NULL`
	}
	q += ` ORDER BY p.archived_at IS NOT NULL, p.key`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Project{}
	for rows.Next() {
		var p Project
		var arch sql.NullString
		if err := rows.Scan(&p.Key, &p.Prefix, &p.Name, &p.Color, &p.WorkflowID, &p.Workflow, &arch, &p.Open, &p.Total); err != nil {
			return nil, err
		}
		p.Archived, p.ArchivedAt = arch.Valid, arch.String
		out = append(out, &p)
	}
	return out, rows.Err()
}

func (s *Store) Project(ctx context.Context, key string) (*Project, error) {
	all, err := s.Projects(ctx, true)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if p.Key == key {
			return p, nil
		}
	}
	return nil, notFound("project %q", key)
}

var (
	reProjectKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,59}$`)
	reStatusKey  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	reColor      = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

func normColor(c string) (string, error) {
	c = strings.ToLower(strings.TrimSpace(c))
	if c != "" && !reColor.MatchString(c) {
		return "", invalid("color %q: expected #rrggbb", c)
	}
	return c, nil
}

func checkName(what, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", invalid("empty name: %s", what)
	}
	if n := len([]rune(v)); n > max {
		return "", invalid("%s: %d characters, at most %d allowed", what, n, max)
	}
	return v, nil
}

func (s *Store) audit(tx *sql.Tx, author, subject, text string) error {
	_, err := tx.Exec(`INSERT INTO audit(at, author, subject, text) VALUES (?,?,?,?)`, s.stamp(), authorOr(author), subject, text)
	return err
}

// ProjectInput — создание и правка проекта; nil-поля не трогаются.
type ProjectInput struct {
	Key        string  `json:"key"`
	Prefix     *string `json:"prefix"` // пусто при создании — выводится из ключа`
	Name       *string `json:"name"`
	Color      *string `json:"color"`
	WorkflowID int64   `json:"workflow_id"`
	Author     string  `json:"author"`
}

func (s *Store) CreateProject(ctx context.Context, in ProjectInput) (*Project, error) {
	key := strings.TrimSpace(in.Key)
	if !reProjectKey.MatchString(key) {
		return nil, invalid("project key %q: lowercase Latin letters, digits, . _ -; up to 60 characters", key)
	}
	name := key
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		name = *in.Name
	}
	name, err := checkName("project name", name, 80)
	if err != nil {
		return nil, err
	}
	color := ""
	if in.Color != nil {
		if color, err = normColor(*in.Color); err != nil {
			return nil, err
		}
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		wid := in.WorkflowID
		if wid == 0 {
			if wid, err = defaultWorkflowID(tx); err != nil {
				return err
			}
		}
		w, err := loadWorkflow(tx, wid)
		if err != nil {
			return err
		}
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM projects WHERE key = ?`, key).Scan(&n)
		if n > 0 {
			return fmt.Errorf("%w: project %q already exists", ErrConflict, key)
		}
		prefix, err := s.pickPrefix(tx, key, in.Prefix)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO projects(key, name, color, workflow_id, created_at, prefix) VALUES (?,?,?,?,?,?)`,
			key, name, color, wid, s.stamp(), prefix); err != nil {
			return err
		}
		return s.audit(tx, in.Author, "project:"+key, fmt.Sprintf("Проект создан: «%s», ключи %s-…, процесс «%s»", name, prefix, w.Name))
	})
	if err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) UpdateProject(ctx context.Context, key string, in ProjectInput) (*Project, error) {
	err := s.write(ctx, func(tx *sql.Tx) error {
		var name, color, prefix string
		var archived sql.NullString
		err := tx.QueryRow(`SELECT name, color, COALESCE(prefix, ''), archived_at FROM projects WHERE key = ?`, key).Scan(&name, &color, &prefix, &archived)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound("project %q", key)
		}
		if err != nil {
			return err
		}
		var changes []string
		if in.Name != nil {
			v, err := checkName("project name", *in.Name, 80)
			if err != nil {
				return err
			}
			if v != name {
				changes = append(changes, fmt.Sprintf("имя «%s» → «%s»", name, v))
				name = v
			}
		}
		if in.Color != nil {
			v, err := normColor(*in.Color)
			if err != nil {
				return err
			}
			if v != color {
				changes = append(changes, fmt.Sprintf("цвет %s → %s", optStr(color), optStr(v)))
				color = v
			}
		}
		if in.Prefix != nil && strings.TrimSpace(*in.Prefix) == "" {
			return invalid("empty key prefix: a project must have one, the current one is %s", optStr(prefix))
		}
		if in.Prefix != nil && strings.ToUpper(strings.TrimSpace(*in.Prefix)) != prefix {
			if archived.Valid {
				return invalid("project %q is archived: its key prefix cannot be changed — unarchive the project first", key)
			}
			v, err := s.pickPrefix(tx, key, in.Prefix)
			if err != nil {
				return err
			}
			// Прежние ключи задач остаются искомыми: TSK-3 после смены на TB
			// всё ещё находит ту же задачу.
			if prefix != "" {
				if _, err := tx.Exec(`INSERT INTO task_keys(key, task_id)
					SELECT ? || '-' || seq, id FROM tasks WHERE project = ? AND seq IS NOT NULL ON CONFLICT DO NOTHING`, prefix, key); err != nil {
					return err
				}
			}
			changes = append(changes, fmt.Sprintf("префикс ключей %s → %s", optStr(prefix), v))
			prefix = v
		}
		if len(changes) == 0 {
			return nil
		}
		if _, err := tx.Exec(`UPDATE projects SET name = ?, color = ?, prefix = ? WHERE key = ?`, name, color, prefix, key); err != nil {
			return err
		}
		return s.audit(tx, in.Author, "project:"+key, "Проект: "+strings.Join(changes, ", "))
	})
	if err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

// pickPrefix — префикс для проекта key: заданный (проверенный и свободный)
// или выведенный из ключа. Занятым считается и префикс из истории ключей
// (task_keys), кроме текущего префикса самого проекта: иначе прежний ключ
// TSK-3 стал бы находить задачу другого проекта.
func (s *Store) pickPrefix(tx *sql.Tx, key string, want *string) (string, error) {
	taken := map[string]bool{}
	retired := map[string]bool{}
	for _, q := range []struct {
		sql string
		to  map[string]bool
	}{
		{`SELECT prefix FROM projects WHERE prefix IS NOT NULL AND key <> ?`, taken},
		// Свой прежний префикс проект может вернуть, если все прежние ключи
		// с ним — задачи этого же проекта: номера в проекте не переиспользуются,
		// так что старый ключ найдёт ту же задачу.
		{`SELECT pfx FROM (SELECT substr(k.key, 1, ` + s.d.pos("'-'", "k.key") + ` - 1) AS pfx, t.project AS p
				FROM task_keys k JOIN tasks t ON t.id = k.task_id) x
			GROUP BY pfx HAVING pfx IS DISTINCT FROM (SELECT prefix FROM projects WHERE key = ?1)
				AND COUNT(CASE WHEN p IS DISTINCT FROM ?1 THEN 1 END) > 0`, retired},
	} {
		ps, err := stringList(tx, q.sql, key)
		if err != nil {
			return "", err
		}
		for _, p := range ps {
			q.to[p] = true
		}
	}
	for p := range retired {
		taken[p] = true
	}
	if want == nil || strings.TrimSpace(*want) == "" {
		return derivePrefix(key, taken), nil
	}
	v, err := normPrefix(*want)
	if err != nil {
		return "", err
	}
	if taken[v] {
		var other string
		if tx.QueryRow(`SELECT key FROM projects WHERE prefix = ? AND key <> ?`, v, key).Scan(&other) == nil {
			return "", fmt.Errorf("%w: prefix %s already belongs to project %q", ErrConflict, v, other)
		}
		return "", fmt.Errorf("%w: prefix %s was used before — the old keys %s-N point to old issues; choose another", ErrConflict, v, v)
	}
	return v, nil
}

// ConfirmError — действие требует подтверждения: в ответе то, что будет
// затронуто (открытые задачи архивируемого проекта, число карточек).
type ConfirmError struct {
	Msg   string
	Tasks []Ref
	Count int
}

func (e *ConfirmError) Error() string { return e.Msg }
func (e *ConfirmError) Unwrap() error { return ErrConflict }

// ArchiveProject прячет проект. Открытые задачи — только с подтверждением:
// их статусы не меняются, но с доски и из бэклога они уйдут.
func (s *Store) ArchiveProject(ctx context.Context, key string, confirm bool, author string) (*Project, error) {
	err := s.write(ctx, func(tx *sql.Tx) error {
		var arch sql.NullString
		err := tx.QueryRow(`SELECT archived_at FROM projects WHERE key = ?`, key).Scan(&arch)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound("project %q", key)
		}
		if err != nil {
			return err
		}
		if arch.Valid {
			return nil
		}
		open, err := refsTx(tx, `t.project = ? AND st.category NOT IN ('done', 'cancelled')`, key)
		if err != nil {
			return err
		}
		if len(open) > 0 && !confirm {
			return &ConfirmError{Msg: fmt.Sprintf("project %q has %d open issues — their statuses will not change, "+
				"but they will leave the board and the backlog; repeat with confirm=true", key, len(open)), Tasks: open, Count: len(open)}
		}
		if _, err := tx.Exec(`UPDATE projects SET archived_at = ? WHERE key = ?`, s.stamp(), key); err != nil {
			return err
		}
		msg := "Проект в архиве"
		if len(open) > 0 {
			ids := make([]int64, len(open))
			for i, r := range open {
				ids[i] = r.ID
			}
			msg += fmt.Sprintf("; открытые задачи остались как были: %s", labelList(tx, ids))
		}
		return s.audit(tx, author, "project:"+key, msg)
	})
	if err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

func (s *Store) UnarchiveProject(ctx context.Context, key, author string) (*Project, error) {
	err := s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE projects SET archived_at = NULL WHERE key = ? AND archived_at IS NOT NULL`, key)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var c int
			tx.QueryRow(`SELECT COUNT(*) FROM projects WHERE key = ?`, key).Scan(&c)
			if c == 0 {
				return notFound("project %q", key)
			}
			return nil
		}
		return s.audit(tx, author, "project:"+key, "Проект возвращён из архива")
	})
	if err != nil {
		return nil, err
	}
	return s.Project(ctx, key)
}

// DeleteProject удаляет проект. С задачами — только если confirmTasks
// совпадает с их числом: задачи удаляются вместе с журналом, связи с другими
// задачами снимаются, и тем пишется событие.
func (s *Store) DeleteProject(ctx context.Context, key string, confirmTasks int, author string) error {
	if s.Snapshot != nil {
		var n int
		s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE project = ?`, key).Scan(&n)
		if n > 0 && n == confirmTasks { // без подтверждения откажем ниже — снимок не нужен
			if err := s.Snapshot(ctx); err != nil {
				return fmt.Errorf("backup before deletion failed, nothing was deleted: %w", err)
			}
		}
	}
	author = authorOr(author)
	return s.write(ctx, func(tx *sql.Tx) error {
		var name string
		if err := tx.QueryRow(`SELECT name FROM projects WHERE key = ?`, key).Scan(&name); errors.Is(err, sql.ErrNoRows) {
			return notFound("project %q", key)
		} else if err != nil {
			return err
		}
		tasks, err := refsTx(tx, `t.project = ?`, key)
		if err != nil {
			return err
		}
		if len(tasks) > 0 && confirmTasks != len(tasks) {
			return &ConfirmError{Msg: fmt.Sprintf("project %q has %d issues — they will be deleted together with their history; "+
				"repeat with delete_tasks=%d", key, len(tasks), len(tasks)), Tasks: tasks, Count: len(tasks)}
		}
		for _, t := range tasks {
			rows, err := tx.Query(`SELECT CASE WHEN src = ? THEN dst ELSE src END FROM task_links WHERE src = ? OR dst = ?`, t.ID, t.ID, t.ID)
			if err != nil {
				return err
			}
			var other []int64
			for rows.Next() {
				var o int64
				if err := rows.Scan(&o); err != nil {
					rows.Close()
					return err
				}
				other = append(other, o)
			}
			rows.Close()
			for _, o := range other {
				var op string
				tx.QueryRow(`SELECT project FROM tasks WHERE id = ?`, o).Scan(&op)
				if op == key {
					continue
				}
				if err := s.touchLog(tx, o, author, fmt.Sprintf("Связь снята: #%d «%s» удалена вместе с проектом %s", t.ID, t.Title, key)); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`DELETE FROM tasks WHERE project = ?`, key); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM projects WHERE key = ?`, key); err != nil {
			return err
		}
		// Срезы cumulative flow уходят вместе с проектом.
		if _, err := tx.Exec(`DELETE FROM flow_daily WHERE project = ?`, key); err != nil {
			return err
		}
		if err := dropChecklistProject(tx, key); err != nil {
			return err
		}
		if err := dropBoardSettings(tx, key); err != nil {
			return err
		}
		return s.audit(tx, author, "project:"+key, fmt.Sprintf("Проект «%s» удалён, задач удалено: %d", name, len(tasks)))
	})
}

// refsTx — короткие ссылки на задачи по условию над t (tasks) и st (task_state).
func refsTx(q querier, where string, args ...any) ([]Ref, error) {
	rows, err := q.Query(`SELECT t.id, t.type, t.seq, st.project_prefix, t.title, t.status, st.label, st.category, st.color, t.priority, t.points
		FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE `+where+` ORDER BY t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ref{}
	for rows.Next() {
		var r Ref
		var pts, seq sql.NullInt64
		var prefix string
		if err := rows.Scan(&r.ID, &r.Type, &seq, &prefix, &r.Title, &r.Status, &r.StatusLabel, &r.Category, &r.StatusColor, &r.Priority, &pts); err != nil {
			return nil, err
		}
		if seq.Valid {
			r.Key = taskKey(prefix, &seq.Int64)
		}
		if pts.Valid {
			p := int(pts.Int64)
			r.Points = &p
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// projectWritable — в проект можно писать (заводить задачи, переносить в
// него, править его задачи). Пустой проект — всегда.
func projectWritable(q querier, key string) error {
	if key == "" {
		return nil
	}
	var arch sql.NullString
	err := q.QueryRow(`SELECT archived_at FROM projects WHERE key = ?`, key).Scan(&arch)
	if errors.Is(err, sql.ErrNoRows) {
		return projectMissing(q, key)
	}
	if err != nil {
		return err
	}
	if arch.Valid {
		return invalid("project %q is archived: its issues are read-only (commenting is allowed), no new ones are created in it or moved into it — unarchive it first", key)
	}
	return nil
}

func projectMissing(q querier, key string) error {
	rows, err := q.Query(`SELECT key FROM projects WHERE archived_at IS NULL ORDER BY key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return err
		}
		keys = append(keys, k)
	}
	return invalid("project %q does not exist; existing: %s (list_projects; create one in \"Projects and workflows\" or via POST /api/projects)", key, strings.Join(keys, ", "))
}

// ---------- процессы: правка и миграция карточек ----------

// WorkflowInput — процесс целиком, как его присылает редактор.
type WorkflowInput struct {
	Name        string            `json:"name"`
	Statuses    []WStatus         `json:"statuses"`
	Transitions []Transition      `json:"transitions"`
	Mapping     map[string]string `json:"mapping"` // удаляемый статус → куда карточки
	DryRun      bool              `json:"dry_run"`
	Author      string            `json:"author"`
	CopyFrom    int64             `json:"copy_from"` // только при создании
}

// Move — сколько карточек переедет из статуса в статус.
type Move struct {
	From      string    `json:"from"`
	FromLabel string    `json:"from_label"`
	To        string    `json:"to"`
	ToLabel   string    `json:"to_label"`
	Count     int       `json:"count"`
	Required  bool      `json:"required"` // без явного mapping не применится
	Options   []WStatus `json:"options"`
	// Категории до и после: при том же ключе From == To переезд — это смена
	// категории (статус остался, а смысл его другой).
	FromCategory string `json:"from_category"`
	ToCategory   string `json:"to_category"`
}

// moves — переезд что-то меняет: другой статус или другая категория.
func (m Move) moves() bool { return m.From != m.To || m.FromCategory != m.ToCategory }

// Plan — предпросмотр (и итог) изменения: что поменяется и куда поедут карточки.
type Plan struct {
	Changes []string `json:"changes"`
	Moves   []Move   `json:"moves"`
	Moved   int      `json:"moved"`
	Applied bool     `json:"applied"`
	Backup  string   `json:"backup,omitempty"`
	// Skipped — карточки архивных проектов, которых изменение не коснулось:
	// они только для чтения.
	Skipped int `json:"skipped_archived"`
}

func validateWorkflow(in *WorkflowInput) error {
	var err error
	if in.Name, err = checkName("workflow name", in.Name, 80); err != nil {
		return err
	}
	if len(in.Statuses) == 0 {
		return invalid("the workflow has no statuses")
	}
	seen := map[string]bool{}
	backlog := false
	for i := range in.Statuses {
		st := &in.Statuses[i]
		st.Key = strings.TrimSpace(st.Key)
		if !reStatusKey.MatchString(st.Key) {
			return invalid("status key %q: lowercase Latin letters, digits and _, starting with a letter, up to 40", st.Key)
		}
		if seen[st.Key] {
			return invalid("status %q appears twice", st.Key)
		}
		seen[st.Key] = true
		if st.Label, err = checkName("label of status "+st.Key, st.Label, 60); err != nil {
			return err
		}
		if st.Color, err = normColor(st.Color); err != nil {
			return err
		}
		if !validCategory(st.Category) {
			return invalid("status category of %q: %q — allowed are backlog, active, waiting, done, cancelled", st.Key, st.Category)
		}
		if st.Category == "backlog" {
			backlog = true
		}
		if st.WIP != nil && *st.WIP <= 0 {
			st.WIP = nil
		}
		if st.WaitsOwner && st.Category != "waiting" {
			return invalid("status %q: \"waits for owner\" is only possible for a status of category waiting", st.Key)
		}
		if st.Queue && st.Category != "active" {
			return invalid("status %q: queue (taken, not started) is only for statuses of category active", st.Key)
		}
	}
	if !backlog {
		return invalid("at least one status of category backlog is required: new issues land there")
	}
	var tr []Transition
	dup := map[Transition]bool{}
	for _, t := range in.Transitions {
		if !seen[t.From] || !seen[t.To] {
			return invalid("transition %s → %s: no such status", t.From, t.To)
		}
		if t.From == t.To || dup[t] {
			continue
		}
		dup[t] = true
		tr = append(tr, t)
	}
	in.Transitions = tr
	return nil
}

// statusCounts — сколько карточек в каждом статусе у задач, живущих по процессу wid.
// statusCounts — карточек в каждом статусе процесса: archived=false — в живых
// проектах, true — в архивных.
func statusCounts(q querier, wid int64, archived bool) (map[string]int, error) {
	rows, err := q.Query(`SELECT t.status, COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE st.workflow_id = ? AND st.project_archived = ? GROUP BY t.status`, wid, archived)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// planMoves — куда поедут карточки из статусов from (с их числом) в процесс
// to. mapping задаёт явно; без него — то же имя или та же категория.
// required — статусы, для которых явный выбор обязателен при применении.
func planMoves(from []WStatus, counts map[string]int, to *Workflow, mapping map[string]string, required func(WStatus) bool) ([]Move, error) {
	var moves []Move
	for _, st := range from {
		n := counts[st.Key]
		if n == 0 {
			continue
		}
		target, explicit := mapping[st.Key]
		if !explicit {
			target = to.MapTo(st)
		}
		ts := to.Status(target)
		if ts == nil {
			return nil, to.unknownStatusErr(target)
		}
		moves = append(moves, Move{From: st.Key, FromLabel: st.Label, To: target, ToLabel: ts.Label, Count: n,
			Required: required(st) && !explicit, Options: to.Statuses, FromCategory: st.Category, ToCategory: ts.Category})
	}
	return moves, nil
}

// Намеренно без проверки DoR/DoD: смена процесса — административная операция (TestTransitionRulesAdminMovesBypass).
// applyMoves переводит карточки по плану: статус, done_at по категории,
// updated_at и событие на каждой. where/args выбирают задачи (процесс или проект).
func (s *Store) applyMoves(tx *sql.Tx, moves []Move, to *Workflow, where string, args []any, author, why string) (int, error) {
	moved := 0
	for _, m := range moves {
		if !m.moves() {
			continue
		}
		ts := to.Status(m.To)
		// Задачи архивных проектов только для чтения: их не трогаем (план
		// считает их в Skipped, а удалить статус с ними не даёт).
		rows, err := tx.Query(`SELECT t.id, t.done_at FROM tasks t JOIN task_state st ON st.task_id = t.id
			WHERE t.status = ? AND NOT st.project_archived AND `+where,
			append([]any{m.From}, args...)...)
		if err != nil {
			return 0, err
		}
		type row struct {
			id   int64
			done sql.NullString
		}
		var ids []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.done); err != nil {
				rows.Close()
				return 0, err
			}
			ids = append(ids, r)
		}
		rows.Close()
		for _, r := range ids {
			var doneAt any
			if isClosed(ts.Category) {
				doneAt = s.stamp()
				if r.done.Valid {
					doneAt = r.done.String
				}
			}
			if _, err := tx.Exec(`UPDATE tasks SET status = ?, done_at = ?, updated_at = ? WHERE id = ?`, m.To, doneAt, s.stamp(), r.id); err != nil {
				return 0, err
			}
			text := fmt.Sprintf("Статус «%s» → «%s»: %s", m.FromLabel, ts.Label, why)
			if m.From == m.To {
				text = fmt.Sprintf("Статус «%s»: категория «%s» → «%s»: %s", ts.Label,
					categoryLabel(m.FromCategory), categoryLabel(m.ToCategory), why)
			}
			if err := s.logTx(tx, r.id, "event", author, text); err != nil {
				return 0, err
			}
			if isClosed(m.FromCategory) != isClosed(ts.Category) {
				if err := s.blockerChanged(tx, r.id, isClosed(ts.Category), author); err != nil {
					return 0, err
				}
			}
			if isClosed(m.FromCategory) && !isClosed(ts.Category) {
				if err := s.detachFromClosedSprint(tx, r.id, author, why); err != nil {
					return 0, err
				}
			}
			moved++
		}
	}
	return moved, nil
}

// archivedReopen — правка процесса не должна переоткрыть задачи проектов в
// архиве. Они только для чтения и не переезжают (applyMoves их пропускает),
// а категория их статуса сменилась бы прямо под ними: сделанная задача стала
// бы открытой внутри закрытого спринта. Отказ называет задачи.
func archivedReopen(tx *sql.Tx, cur, next *Workflow) error {
	var args []any
	var ph, names []string
	for _, st := range cur.Statuses {
		ns := next.Status(st.Key)
		if !isClosed(st.Category) || ns == nil || isClosed(ns.Category) {
			continue
		}
		args = append(args, st.Key)
		ph = append(ph, "?")
		names = append(names, "«"+st.Label+"»")
	}
	if len(args) == 0 {
		return nil
	}
	refs, err := refsTx(tx, `st.workflow_id = ? AND st.project_archived AND t.status IN (`+strings.Join(ph, ",")+`)`,
		append([]any{cur.ID}, args...)...)
	if err != nil || len(refs) == 0 {
		return err
	}
	var hs []string
	for i, r := range refs {
		if i == 10 {
			hs = append(hs, fmt.Sprintf("and %d more", len(refs)-10))
			break
		}
		h := r.Key
		if h == "" {
			h = "#" + strconv.FormatInt(r.ID, 10)
		}
		hs = append(hs, h)
	}
	return invalid("the edit would reopen issues of archived projects: %s — status %s becomes open. An archive is read-only: unarchive the project or keep the status in a closed category",
		strings.Join(hs, ", "), strings.Join(names, ", "))
}

// migrationHook — точка отказа для тестов: вызывается посреди применения,
// после переезда карточек, до записи процесса.
var migrationHook func(step string) error

func (s *Store) snapshotBefore(ctx context.Context, plan *Plan) error {
	if s.Snapshot == nil {
		return nil
	}
	for _, m := range plan.Moves {
		if m.moves() && m.Count > 0 {
			if err := s.Snapshot(ctx); err != nil {
				return fmt.Errorf("backup before the migration failed, nothing was changed: %w", err)
			}
			plan.Backup = "ok"
			return nil
		}
	}
	return nil
}

// CreateWorkflow — новый процесс: копия существующего (copy_from) или
// переданный целиком.
func (s *Store) CreateWorkflow(ctx context.Context, in WorkflowInput) (*Workflow, error) {
	if in.CopyFrom != 0 {
		src, err := loadWorkflow(s.db, in.CopyFrom)
		if err != nil {
			return nil, err
		}
		in.Statuses, in.Transitions = src.Statuses, src.Transitions
	}
	if err := validateWorkflow(&in); err != nil {
		return nil, err
	}
	var id int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM workflows WHERE name = ?`, in.Name).Scan(&n)
		if n > 0 {
			return fmt.Errorf("%w: workflow \"%s\" already exists", ErrConflict, in.Name)
		}
		res, err := insertID(tx, `INSERT INTO workflows(name, created_at, updated_at) VALUES (?,?,?)`, in.Name, s.stamp(), s.stamp())
		if err != nil {
			return err
		}
		id = res
		if err := writeStatuses(tx, id, in.Statuses, in.Transitions); err != nil {
			return err
		}
		return s.audit(tx, in.Author, "workflow:"+strconv.FormatInt(id, 10),
			fmt.Sprintf("Процесс «%s» создан: %s", in.Name, describeStatuses(in.Statuses)))
	})
	if err != nil {
		return nil, err
	}
	return loadWorkflow(s.db, id)
}

func describeStatuses(ss []WStatus) string {
	parts := make([]string, len(ss))
	for i, st := range ss {
		parts[i] = fmt.Sprintf("%s «%s» [%s]", st.Key, st.Label, st.Category)
	}
	return strings.Join(parts, ", ")
}

// writeStatuses переписывает статусы и переходы процесса. Удалённые
// статусы к этому моменту уже без карточек.
func writeStatuses(tx *sql.Tx, wid int64, ss []WStatus, tr []Transition) error {
	if _, err := tx.Exec(`DELETE FROM workflow_transitions WHERE workflow_id = ?`, wid); err != nil {
		return err
	}
	keep := make([]any, 0, len(ss)+1)
	keep = append(keep, wid)
	ph := make([]string, len(ss))
	for i, st := range ss {
		keep = append(keep, st.Key)
		ph[i] = "?"
	}
	if _, err := tx.Exec(`DELETE FROM workflow_statuses WHERE workflow_id = ? AND key NOT IN (`+strings.Join(ph, ",")+`)`, keep...); err != nil {
		return err
	}
	for i, st := range ss {
		if _, err := tx.Exec(`INSERT INTO workflow_statuses(workflow_id, key, label, color, category, wip, waits_owner, queue, pos) VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(workflow_id, key) DO UPDATE SET label = excluded.label, color = excluded.color,
				category = excluded.category, wip = excluded.wip, waits_owner = excluded.waits_owner, queue = excluded.queue, pos = excluded.pos`,
			wid, st.Key, st.Label, st.Color, st.Category, st.WIP, st.WaitsOwner, st.Queue, i); err != nil {
			return err
		}
	}
	for _, t := range tr {
		if _, err := tx.Exec(`INSERT INTO workflow_transitions(workflow_id, from_key, to_key) VALUES (?,?,?)`, wid, t.From, t.To); err != nil {
			return err
		}
	}
	return nil
}

// diffWorkflow — человеческое описание правки процесса для журнала и предпросмотра.
func diffWorkflow(cur *Workflow, in *WorkflowInput) []string {
	var ch []string
	if cur.Name != in.Name {
		ch = append(ch, fmt.Sprintf("имя «%s» → «%s»", cur.Name, in.Name))
	}
	newKeys := map[string]bool{}
	for _, st := range in.Statuses {
		newKeys[st.Key] = true
		old := cur.Status(st.Key)
		if old == nil {
			ch = append(ch, fmt.Sprintf("добавлен статус %s «%s» [%s]", st.Key, st.Label, categoryLabel(st.Category)))
			continue
		}
		if old.Label != st.Label {
			ch = append(ch, fmt.Sprintf("статус %s переименован: «%s» → «%s» (карточки на месте)", st.Key, old.Label, st.Label))
		}
		if old.Category != st.Category {
			ch = append(ch, fmt.Sprintf("статус %s: категория %s → %s", st.Key, categoryLabel(old.Category), categoryLabel(st.Category)))
		}
		if old.Color != st.Color {
			ch = append(ch, fmt.Sprintf("статус %s: цвет %s → %s", st.Key, optStr(old.Color), optStr(st.Color)))
		}
		if optInt(old.WIP) != optInt(st.WIP) {
			ch = append(ch, fmt.Sprintf("статус %s: WIP %s → %s", st.Key, optInt(old.WIP), optInt(st.WIP)))
		}
		if old.Queue != st.Queue {
			ch = append(ch, fmt.Sprintf("status %s: queue %s → %s", st.Key, yesNo(old.Queue), yesNo(st.Queue)))
		}
	}
	for _, st := range cur.Statuses {
		if !newKeys[st.Key] {
			ch = append(ch, fmt.Sprintf("удалён статус %s «%s»", st.Key, st.Label))
		}
	}
	var curOrder, newOrder []string
	for _, st := range cur.Statuses {
		if newKeys[st.Key] {
			curOrder = append(curOrder, st.Key)
		}
	}
	for _, st := range in.Statuses {
		if cur.Status(st.Key) != nil {
			newOrder = append(newOrder, st.Key)
		}
	}
	if strings.Join(curOrder, ",") != strings.Join(newOrder, ",") {
		ch = append(ch, "новый порядок: "+strings.Join(newOrder, ", "))
	}
	trs := func(ts []Transition) string {
		parts := make([]string, len(ts))
		for i, t := range ts {
			parts[i] = t.From + "→" + t.To
		}
		sort.Strings(parts)
		if len(parts) == 0 {
			return "свободные"
		}
		return strings.Join(parts, " ")
	}
	if a, b := trs(cur.Transitions), trs(in.Transitions); a != b {
		ch = append(ch, fmt.Sprintf("переходы: %s → %s", a, b))
	}
	return ch
}

// SaveWorkflow — правка процесса целиком. Удаляемые статусы с карточками
// требуют mapping (куда их): в предпросмотре (dry_run) предлагается
// соответствие по категории, применение без явного mapping отказывает.
// Применение — после резервной копии, одной транзакцией.
func (s *Store) SaveWorkflow(ctx context.Context, id int64, in WorkflowInput) (*Plan, error) {
	if err := validateWorkflow(&in); err != nil {
		return nil, err
	}
	in.Author = authorOr(in.Author)
	cur, err := loadWorkflow(s.db, id)
	if err != nil {
		return nil, err
	}
	next := &Workflow{ID: id, Name: in.Name, Statuses: in.Statuses, Transitions: in.Transitions}
	plan, err := s.planWorkflow(s.db, cur, next, &in)
	if err != nil {
		return nil, err
	}
	if in.DryRun {
		return plan, nil
	}
	for _, m := range plan.Moves {
		if m.Required {
			return plan, invalid("status \"%s\" is being deleted, but it holds %d issues — specify in mapping where they go (suggested: %s)",
				m.FromLabel, m.Count, m.To)
		}
	}
	if err := s.snapshotBefore(ctx, plan); err != nil {
		return nil, err
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		// Перечитываем внутри транзакции: между предпросмотром и записью
		// кто-то мог перевести карточки.
		cur, err := loadWorkflow(tx, id)
		if err != nil {
			return err
		}
		p, err := s.planWorkflow(tx, cur, next, &in)
		if err != nil {
			return err
		}
		for _, m := range p.Moves {
			if m.Required {
				return invalid("status \"%s\" is being deleted, but it holds %d issues — specify in mapping where they go", m.FromLabel, m.Count)
			}
		}
		if err := archivedReopen(tx, cur, next); err != nil {
			return err
		}
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM workflows WHERE name = ? AND id <> ?`, in.Name, id).Scan(&n)
		if n > 0 {
			return fmt.Errorf("%w: workflow \"%s\" already exists", ErrConflict, in.Name)
		}
		// Сначала новые статусы (куда поедут карточки), потом переезд, потом удаление старых.
		if err := upsertStatuses(tx, id, in.Statuses); err != nil {
			return err
		}
		moved, err := s.applyMoves(tx, p.Moves, next, `st.workflow_id = ?`, []any{id}, in.Author,
			"изменён процесс проекта («"+in.Name+"»)")
		if err != nil {
			return err
		}
		if migrationHook != nil {
			if err := migrationHook("workflow"); err != nil {
				return err
			}
		}
		if err := writeStatuses(tx, id, in.Statuses, in.Transitions); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE workflows SET name = ?, updated_at = ? WHERE id = ?`, in.Name, s.stamp(), id); err != nil {
			return err
		}
		p.Moved, p.Applied, p.Backup = moved, true, plan.Backup
		*plan = *p
		text := "Процесс «" + in.Name + "»: " + strings.Join(p.Changes, "; ")
		if len(p.Changes) == 0 {
			text = "Процесс «" + in.Name + "» сохранён без изменений"
		}
		if moved > 0 {
			text += fmt.Sprintf("; карточек переехало: %d", moved)
		}
		return s.audit(tx, in.Author, "workflow:"+strconv.FormatInt(id, 10), text)
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func upsertStatuses(tx *sql.Tx, wid int64, ss []WStatus) error {
	// pos временно уводится за пределы, чтобы новые статусы встали рядом со
	// старыми без конфликтов; окончательный порядок пишет writeStatuses.
	for i, st := range ss {
		if _, err := tx.Exec(`INSERT INTO workflow_statuses(workflow_id, key, label, color, category, wip, waits_owner, queue, pos) VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(workflow_id, key) DO UPDATE SET label = excluded.label, color = excluded.color,
				category = excluded.category, wip = excluded.wip, waits_owner = excluded.waits_owner, queue = excluded.queue`,
			wid, st.Key, st.Label, st.Color, st.Category, st.WIP, st.WaitsOwner, st.Queue, 1000+i); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) planWorkflow(q querier, cur, next *Workflow, in *WorkflowInput) (*Plan, error) {
	counts, err := statusCounts(q, cur.ID, false)
	if err != nil {
		return nil, err
	}
	archived, err := statusCounts(q, cur.ID, true)
	if err != nil {
		return nil, err
	}
	var removed, recat []WStatus
	skipped := 0
	for _, st := range cur.Statuses {
		ns := next.Status(st.Key)
		switch {
		case ns == nil:
			if n := archived[st.Key]; n > 0 {
				return nil, invalid("status \"%s\" holds issues of archived projects (%d) — they are read-only; "+
					"unarchive the projects or keep the status", st.Label, n)
			}
			removed = append(removed, st)
		case ns.Category != st.Category:
			// Тот же статус, другая категория: для карточек это переезд —
			// done_at, блокеры, доска, — со снимком и событием на каждой.
			recat = append(recat, st)
			skipped += archived[st.Key]
		}
	}
	for k := range in.Mapping {
		if next.Status(k) != nil {
			delete(in.Mapping, k) // статус остаётся — его карточки никуда не едут
		}
	}
	moves, err := planMoves(removed, counts, next, in.Mapping, func(WStatus) bool { return true })
	if err != nil {
		return nil, err
	}
	re, err := planMoves(recat, counts, next, nil, func(WStatus) bool { return false })
	if err != nil {
		return nil, err
	}
	return &Plan{Changes: diffWorkflow(cur, in), Moves: append(moves, re...), Skipped: skipped}, nil
}

// DeleteWorkflow — только неиспользуемый и не процесс по умолчанию.
func (s *Store) DeleteWorkflow(ctx context.Context, id int64, author string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		w, err := loadWorkflow(tx, id)
		if err != nil {
			return err
		}
		if w.Default {
			return invalid("workflow \"%s\" is the default (issues without a project live by it), it cannot be deleted", w.Name)
		}
		if len(w.Projects) > 0 {
			return invalid("workflow \"%s\" is used by projects: %s — move them to another one first", w.Name, strings.Join(w.Projects, ", "))
		}
		if _, err := tx.Exec(`DELETE FROM workflows WHERE id = ?`, id); err != nil {
			return err
		}
		return s.audit(tx, author, "workflow:"+strconv.FormatInt(id, 10), "Процесс «"+w.Name+"» удалён")
	})
}

// ProjectWorkflowInput — смена процесса проекта.
type ProjectWorkflowInput struct {
	WorkflowID int64             `json:"workflow_id"`
	Mapping    map[string]string `json:"mapping"` // статус старого процесса → статус нового
	DryRun     bool              `json:"dry_run"`
	Author     string            `json:"author"`
}

// SetProjectWorkflow переводит проект на другой процесс. Карточки статусов,
// которых в новом процессе нет, требуют mapping; по умолчанию — тот же ключ
// или та же категория. Применение — после резервной копии, одной транзакцией.
func (s *Store) SetProjectWorkflow(ctx context.Context, key string, in ProjectWorkflowInput) (*Plan, error) {
	in.Author = authorOr(in.Author)
	plan, ws, err := s.planProject(s.db, key, &in)
	if err != nil {
		return nil, err
	}
	if in.DryRun || ws[0].ID == ws[1].ID {
		return plan, nil // тот же процесс — менять и записывать в журнал нечего
	}
	for _, m := range plan.Moves {
		if m.Required {
			return plan, invalid("status \"%s\" is not in the new workflow, but it holds %d issues — specify in mapping where they go (suggested: %s)",
				m.FromLabel, m.Count, m.To)
		}
	}
	if err := s.snapshotBefore(ctx, plan); err != nil {
		return nil, err
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		if err := projectWritable(tx, key); err != nil {
			return err
		}
		p, ws, err := s.planProject(tx, key, &in)
		if err != nil {
			return err
		}
		for _, m := range p.Moves {
			if m.Required {
				return invalid("status \"%s\" is not in the new workflow — specify in mapping where its issues go", m.FromLabel)
			}
		}
		if _, err := tx.Exec(`UPDATE projects SET workflow_id = ? WHERE key = ?`, in.WorkflowID, key); err != nil {
			return err
		}
		if migrationHook != nil {
			if err := migrationHook("project"); err != nil {
				return err
			}
		}
		moved, err := s.applyMoves(tx, p.Moves, ws[1], `t.project = ?`, []any{key}, in.Author,
			"изменён процесс проекта («"+ws[0].Name+"» → «"+ws[1].Name+"»)")
		if err != nil {
			return err
		}
		p.Moved, p.Applied, p.Backup = moved, true, plan.Backup
		*plan = *p
		return s.audit(tx, in.Author, "project:"+key, fmt.Sprintf("Процесс проекта: «%s» → «%s»; карточек переехало: %d",
			ws[0].Name, ws[1].Name, moved))
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func (s *Store) planProject(q querier, key string, in *ProjectWorkflowInput) (*Plan, [2]*Workflow, error) {
	var ws [2]*Workflow
	cur, err := workflowOf(q, key)
	if err != nil {
		return nil, ws, err
	}
	next, err := loadWorkflow(q, in.WorkflowID)
	if err != nil {
		return nil, ws, err
	}
	ws = [2]*Workflow{cur, next}
	rows, err := q.Query(`SELECT status, COUNT(*) FROM tasks WHERE project = ? GROUP BY status`, key)
	if err != nil {
		return nil, ws, err
	}
	counts := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			rows.Close()
			return nil, ws, err
		}
		counts[k] = n
	}
	rows.Close()
	moves, err := planMoves(cur.Statuses, counts, next, in.Mapping, func(st WStatus) bool { return next.Status(st.Key) == nil })
	if err != nil {
		return nil, ws, err
	}
	plan := &Plan{Moves: moves}
	if cur.ID == next.ID {
		plan.Changes = []string{"процесс тот же — ничего не меняется"}
		plan.Moves = nil
	} else {
		plan.Changes = []string{fmt.Sprintf("проект %s: процесс «%s» → «%s»", key, cur.Name, next.Name)}
	}
	return plan, ws, nil
}

func (s *Store) Workflows(ctx context.Context) ([]*Workflow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM workflows ORDER BY is_default DESC, name`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := []*Workflow{}
	for _, id := range ids {
		w, err := loadWorkflow(s.db, id)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

func (s *Store) WorkflowOf(ctx context.Context, project string) (*Workflow, error) {
	return workflowOf(s.db, project)
}

func (s *Store) Workflow(ctx context.Context, id int64) (*Workflow, error) {
	return loadWorkflow(s.db, id)
}

// AuditEntry — запись журнала настроек.
type AuditEntry struct {
	At      string `json:"at"`
	Author  string `json:"author"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

func (s *Store) Audit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT at, author, subject, text FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.At, &e.Author, &e.Subject, &e.Text); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---------- метки ----------

type Label struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
	Usage       int    `json:"usage"`
	// Skipped — после слияния: задачи архивных проектов, которых оно не коснулось.
	Skipped int `json:"skipped_archived,omitempty"`
}

func (s *Store) Labels(ctx context.Context) ([]*Label, error) {
	return labelsQ(s.db)
}

func labelsQ(q querier) ([]*Label, error) {
	rows, err := q.Query(`SELECT l.key, l.name, l.color, l.description, (SELECT COUNT(*) FROM task_tags g WHERE g.tag = l.key)
		FROM labels l ORDER BY l.key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Label{}
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.Key, &l.Name, &l.Color, &l.Description, &l.Usage); err != nil {
			return nil, err
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

// LabelsError — у задачи метки, которых нет. Клиенту — что предложить создать.
type LabelsError struct {
	Missing  []string
	Existing []string
}

func (e *LabelsError) Error() string {
	ex := strings.Join(e.Existing, ", ")
	if ex == "" {
		ex = "none yet"
	}
	return fmt.Sprintf("no such labels: %s. Existing: %s. Pick from the list or create them (create_labels=true)",
		strings.Join(e.Missing, ", "), ex)
}

func (e *LabelsError) Unwrap() error { return ErrInvalid }

// ensureLabels проверяет, что метки есть; create — заводит недостающие.
func (s *Store) ensureLabels(tx *sql.Tx, tags []string, create bool, author string) error {
	var missing []string
	for _, t := range tags {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM labels WHERE key = ?`, t).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if !create {
		all, err := labelsQ(tx)
		if err != nil {
			return err
		}
		e := &LabelsError{Missing: missing}
		for _, l := range all {
			e.Existing = append(e.Existing, l.Key)
		}
		return e
	}
	for _, t := range missing {
		if len([]rune(t)) > 60 {
			return invalid("label %q is longer than 60 characters", t)
		}
		if _, err := tx.Exec(`INSERT INTO labels(key, name, created_at) VALUES (?,?,?)`, t, t, s.stamp()); err != nil {
			return err
		}
		if err := s.audit(tx, author, "label:"+t, "Метка создана при правке задачи"); err != nil {
			return err
		}
	}
	return nil
}

// LabelInput — создание и правка метки; nil-поля не трогаются.
type LabelInput struct {
	Key         string  `json:"key"`
	Name        *string `json:"name"`
	Color       *string `json:"color"`
	Description *string `json:"description"`
	Author      string  `json:"author"`
}

func (s *Store) CreateLabel(ctx context.Context, in LabelInput) (*Label, error) {
	keys := normTags([]string{in.Key})
	if len(keys) != 1 {
		return nil, invalid("label key %q", in.Key)
	}
	key := keys[0]
	if len([]rune(key)) > 60 {
		return nil, invalid("label key is longer than 60 characters")
	}
	name := key
	var err error
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		if name, err = checkName("label name", *in.Name, 60); err != nil {
			return nil, err
		}
	}
	color, desc := "", ""
	if in.Color != nil {
		if color, err = normColor(*in.Color); err != nil {
			return nil, err
		}
	}
	if in.Description != nil {
		desc = strings.TrimSpace(*in.Description)
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM labels WHERE key = ?`, key).Scan(&n)
		if n > 0 {
			return fmt.Errorf("%w: label %q already exists", ErrConflict, key)
		}
		if taken, err := labelNameTaken(tx, name, key); err != nil {
			return err
		} else if taken {
			return fmt.Errorf("%w: a label named \"%s\" already exists (case-insensitive)", ErrConflict, name)
		}
		if _, err := tx.Exec(`INSERT INTO labels(key, name, color, description, created_at) VALUES (?,?,?,?,?)`,
			key, name, color, desc, s.stamp()); err != nil {
			return err
		}
		return s.audit(tx, in.Author, "label:"+key, fmt.Sprintf("Метка создана: «%s»", name))
	})
	if err != nil {
		return nil, err
	}
	return s.label(ctx, key)
}

func (s *Store) label(ctx context.Context, key string) (*Label, error) {
	all, err := s.Labels(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range all {
		if l.Key == key {
			return l, nil
		}
	}
	return nil, notFound("label %q", key)
}

// UpdateLabel — имя, цвет, описание. Ключ не меняется, поэтому задачи
// остаются со своей меткой.
func (s *Store) UpdateLabel(ctx context.Context, key string, in LabelInput) (*Label, error) {
	err := s.write(ctx, func(tx *sql.Tx) error {
		var name, color, desc string
		err := tx.QueryRow(`SELECT name, color, description FROM labels WHERE key = ?`, key).Scan(&name, &color, &desc)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound("label %q", key)
		}
		if err != nil {
			return err
		}
		var ch []string
		if in.Name != nil {
			v, err := checkName("label name", *in.Name, 60)
			if err != nil {
				return err
			}
			if v != name {
				if taken, err := labelNameTaken(tx, v, key); err != nil {
					return err
				} else if taken {
					return fmt.Errorf("%w: a label named \"%s\" already exists (case-insensitive)", ErrConflict, v)
				}
				ch = append(ch, fmt.Sprintf("имя «%s» → «%s»", name, v))
				name = v
			}
		}
		if in.Color != nil {
			v, err := normColor(*in.Color)
			if err != nil {
				return err
			}
			if v != color {
				ch = append(ch, fmt.Sprintf("цвет %s → %s", optStr(color), optStr(v)))
				color = v
			}
		}
		if in.Description != nil && strings.TrimSpace(*in.Description) != desc {
			desc = strings.TrimSpace(*in.Description)
			if len([]rune(desc)) > 500 {
				return invalid("label description is longer than 500 characters")
			}
			ch = append(ch, "описание изменено")
		}
		if len(ch) == 0 {
			return nil
		}
		if _, err := tx.Exec(`UPDATE labels SET name = ?, color = ?, description = ? WHERE key = ?`, name, color, desc, key); err != nil {
			return err
		}
		return s.audit(tx, in.Author, "label:"+key, "Метка: "+strings.Join(ch, ", "))
	})
	if err != nil {
		return nil, err
	}
	return s.label(ctx, key)
}

// StatusInfo — статус глазами всех процессов (list_statuses без проекта).
type StatusInfo struct {
	Key       string   `json:"key"`
	Label     string   `json:"label"`
	Category  string   `json:"category"`
	Color     string   `json:"color"`
	Workflows []string `json:"workflows"`
}

// MergeLabel вливает метку from в into одной транзакцией: на каждой задаче
// from заменяется на into, событие на каждой. Задачи архивных проектов только
// для чтения — их не трогаем (Skipped), и from остаётся ради них.
func (s *Store) MergeLabel(ctx context.Context, from, into, author string) (*Label, error) {
	if from == into {
		return nil, invalid("a label cannot be merged into itself")
	}
	author = authorOr(author)
	skipped := 0
	err := s.write(ctx, func(tx *sql.Tx) error {
		var fn, in string
		if err := tx.QueryRow(`SELECT name FROM labels WHERE key = ?`, from).Scan(&fn); errors.Is(err, sql.ErrNoRows) {
			return notFound("label %q", from)
		} else if err != nil {
			return err
		}
		if err := tx.QueryRow(`SELECT name FROM labels WHERE key = ?`, into).Scan(&in); errors.Is(err, sql.ErrNoRows) {
			return notFound("label %q", into)
		} else if err != nil {
			return err
		}
		ids, err := labelTasks(tx, from, false)
		if err != nil {
			return err
		}
		arch, err := labelTasks(tx, from, true)
		if err != nil {
			return err
		}
		skipped = len(arch)
		for _, id := range ids {
			if _, err := tx.Exec(`INSERT INTO task_tags(task_id, tag) VALUES (?, ?) ON CONFLICT DO NOTHING`, id, into); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM task_tags WHERE task_id = ? AND tag = ?`, id, from); err != nil {
				return err
			}
			if err := s.touchLog(tx, id, author, fmt.Sprintf("Метки: «%s» объединена с «%s»", fn, in)); err != nil {
				return err
			}
		}
		text := fmt.Sprintf("Метка «%s» (%s) влита в «%s»; задач: %d", fn, from, in, len(ids))
		if skipped == 0 {
			if _, err := tx.Exec(`DELETE FROM labels WHERE key = ?`, from); err != nil {
				return err
			}
		} else {
			text += fmt.Sprintf("; на задачах архивных проектов (%d) «%s» осталась — они только для чтения", skipped, fn)
		}
		return s.audit(tx, author, "label:"+into, text)
	})
	if err != nil {
		return nil, err
	}
	l, err := s.label(ctx, into)
	if l != nil {
		l.Skipped = skipped
	}
	return l, err
}

// labelTasks — задачи с меткой: archived=false — живых проектов, true — архивных.
func labelTasks(tx *sql.Tx, key string, archived bool) ([]int64, error) {
	rows, err := tx.Query(`SELECT tt.task_id FROM task_tags tt JOIN task_state st ON st.task_id = tt.task_id
		WHERE tt.tag = ? AND st.project_archived = ? ORDER BY tt.task_id`, key, archived)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// DeleteLabel снимает метку с задач (confirm — их число, иначе ConfirmError) и
// удаляет её. Задачи архивных проектов не трогаются: если метка есть на них,
// она снимается только с живых и остаётся (skipped — сколько таких задач).
func (s *Store) DeleteLabel(ctx context.Context, key string, confirm int, author string) (skipped int, err error) {
	author = authorOr(author)
	err = s.write(ctx, func(tx *sql.Tx) error {
		var name string
		if err := tx.QueryRow(`SELECT name FROM labels WHERE key = ?`, key).Scan(&name); errors.Is(err, sql.ErrNoRows) {
			return notFound("label %q", key)
		} else if err != nil {
			return err
		}
		ids, err := labelTasks(tx, key, false)
		if err != nil {
			return err
		}
		arch, err := labelTasks(tx, key, true)
		if err != nil {
			return err
		}
		skipped = len(arch)
		if len(ids) == 0 && skipped > 0 {
			return invalid("label \"%s\" is only on issues of archived projects (%d) — they are read-only; "+
				"unarchive the project to remove it", name, skipped)
		}
		if len(ids) > 0 && confirm != len(ids) {
			return &ConfirmError{Msg: fmt.Sprintf("label \"%s\" is set on %d issues — it will be removed from them; repeat with confirm=%d",
				name, len(ids), len(ids)), Count: len(ids)}
		}
		for _, id := range ids {
			if _, err := tx.Exec(`DELETE FROM task_tags WHERE task_id = ? AND tag = ?`, id, key); err != nil {
				return err
			}
			if err := s.touchLog(tx, id, author, fmt.Sprintf("Метка «%s» удалена", name)); err != nil {
				return err
			}
		}
		if skipped > 0 {
			return s.audit(tx, author, "label:"+key, fmt.Sprintf("Метка «%s» снята с задач: %d; осталась на задачах архивных проектов: %d",
				name, len(ids), skipped))
		}
		if _, err := tx.Exec(`DELETE FROM labels WHERE key = ?`, key); err != nil {
			return err
		}
		return s.audit(tx, author, "label:"+key, fmt.Sprintf("Метка «%s» удалена, снята с задач: %d", name, len(ids)))
	})
	return skipped, err
}

// labelNameTaken — имя занято другой меткой без учёта регистра (в Go: lower()
// SQLite понимает только ASCII, а имена у нас русские).
func labelNameTaken(tx *sql.Tx, name, exceptKey string) (bool, error) {
	rows, err := tx.Query(`SELECT key, name FROM labels`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, n string
		if err := rows.Scan(&k, &n); err != nil {
			return false, err
		}
		if k != exceptKey && strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(name)) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) AllStatuses(ctx context.Context) ([]StatusInfo, error) {
	wfs, err := s.Workflows(ctx)
	if err != nil {
		return nil, err
	}
	var out []StatusInfo
	idx := map[string]int{}
	for _, w := range wfs {
		for _, st := range w.Statuses {
			k := st.Key + "\x1f" + st.Category
			if i, ok := idx[k]; ok {
				out[i].Workflows = append(out[i].Workflows, w.Name)
				continue
			}
			idx[k] = len(out)
			out = append(out, StatusInfo{Key: st.Key, Label: st.Label, Category: st.Category, Color: st.Color, Workflows: []string{w.Name}})
		}
	}
	return out, nil
}

// Роли статусов процесса (DOSKA-138). Экран статуса, дашборд и инструкции MCP
// говорят «в работе», «на ревью», «ждёт владельца», «ждёт устройство», а не
// ключами статусов: ключ — данные процесса, а роль выводится из категории и
// флагов. Здесь же единственное место, где движок знает ключ «ревью»:
// DOSKA-103/104 заменят его флагом статуса в данных процесса.
const (
	roleProgress    = "progress"     // active, не очередь, не ревью
	roleQueue       = "queue"        // active с флагом очереди
	roleReview      = "review"       // active с ключом ревью
	roleWaitsOwner  = "waits_owner"  // waiting с флагом «ждёт владельца»
	roleWaitsDevice = "waits_device" // waiting без этого флага
)

// reviewStatusKey — ключ статуса «на ревью»; подпись («Ревью», «CR») ничего не решает.
// Читает его только statusRole.
const reviewStatusKey = "review"

// statusRole — роль статуса по ключу, категории и флагам; "" — у статуса нет роли
// (backlog, done, cancelled). Ревью сильнее очереди: так «на ревью» считалось всегда.
func statusRole(key, category string, queue, waitsOwner bool) string {
	switch category {
	case "active":
		switch {
		case key == reviewStatusKey:
			return roleReview
		case queue:
			return roleQueue
		}
		return roleProgress
	case "waiting":
		if waitsOwner {
			return roleWaitsOwner
		}
		return roleWaitsDevice
	}
	return ""
}

// StatusRoles — ключи статусов процесса по ролям, в порядке процесса.
type StatusRoles map[string][]string

// Roles раскладывает статусы процесса по ролям.
func (w *Workflow) Roles() StatusRoles {
	r := StatusRoles{}
	for _, st := range w.Statuses {
		if role := statusRole(st.Key, st.Category, st.Queue, st.WaitsOwner); role != "" {
			r[role] = append(r[role], st.Key)
		}
	}
	return r
}

// Keys — ключи роли. У роли «ревью» без статусов в процессе остаётся ключ движка:
// ссылка списка «На ревью» на экране статуса вела туда и раньше, на пустую выдачу.
func (r StatusRoles) Keys(role string) []string {
	if ks := r[role]; len(ks) > 0 || role != roleReview {
		return ks
	}
	return []string{reviewStatusKey}
}

// First — первый статус роли в порядке процесса ("" — роли в процессе нет).
func (r StatusRoles) First(role string) string {
	if ks := r[role]; len(ks) > 0 {
		return ks[0]
	}
	return ""
}
