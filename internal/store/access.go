package store

// Применение доступа (DOSKA-174) к запросам хранилища: принципал лежит в контексте
// (issue/principal.go), токен и внутренние вызовы без него видят всё.

import (
	"context"
	"database/sql"
	"regexp"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Принципал — модель прав в internal/issue (principal.go); здесь короткие имена для запросов хранилища. Решение,
// кто что видит, принадлежит модели; хранилище лишь строит из него условие SQL.

func PrincipalOf(ctx context.Context) *issue.Principal { return issue.PrincipalOf(ctx) }

func canSee(ctx context.Context, project string) bool { return issue.CanSee(ctx, project) }

// IsAdmin — настройки, пользователи, спринты, релизы.
func IsAdmin(ctx context.Context) bool { return issue.IsAdmin(ctx) }

func visibleProjects(ctx context.Context) []string { return PrincipalOf(ctx).VisibleKeys() }

// requireWrite: 404 для невидимого проекта, 403 для viewer.
func requireWrite(ctx context.Context, project string) error {
	return PrincipalOf(ctx).RequireWrite(project)
}

// VisSQL — условие «проект в col виден»; пусто, если ограничений нет. Задача без проекта
// (NULL) не видна никому, кроме администратора.
func VisSQL(ctx context.Context, col string) (string, []any) {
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
	if err := s.DB.QueryRowContext(ctx, `SELECT project FROM tasks WHERE id = ?`, id).Scan(&p); err != nil {
		if err == sql.ErrNoRows {
			return "", taskNotFound(id)
		}
		return "", err
	}
	return p.String, nil
}

// CanSeeTask — задача существует и видна; для невидимой — тот же 404, что для несуществующей.
func (s *Store) CanSeeTask(ctx context.Context, id int64) error {
	if PrincipalOf(ctx) == nil {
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
	if PrincipalOf(ctx) == nil {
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

func hiddenProject(p string) error { return i18n.NotFound("err.nf.project", p) }

// WhoFor — чьи уведомления и сводку показывать: вошедший пользователь видит только свои
// (владелец — под прежним именем «владелец»).
func WhoFor(ctx context.Context, who string) string {
	if p := PrincipalOf(ctx); p != nil && p.Name != issue.OwnerUser {
		return p.Name
	}
	return who
}

// taskVia — задача, к которой относится запись, вложение или списание; ErrNotFound, если нет.
// table — только литералы из этого файла.
func (s *Store) taskVia(ctx context.Context, table string, id int64) (int64, error) {
	var tid int64
	if err := s.DB.QueryRowContext(ctx, `SELECT task_id FROM `+table+` WHERE id = ?`, id).Scan(&tid); err != nil {
		if err == sql.ErrNoRows {
			return 0, i18n.NotFound("err.nf.ref", id)
		}
		return 0, err
	}
	return tid, nil
}

func (s *Store) seeVia(ctx context.Context, table string, id int64) error {
	if PrincipalOf(ctx) == nil {
		return nil
	}
	tid, err := s.taskVia(ctx, table, id)
	if err != nil {
		return err
	}
	return s.CanSeeTask(ctx, tid)
}

func (s *Store) writeVia(ctx context.Context, table string, id int64) error {
	if PrincipalOf(ctx) == nil {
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

// refTokenRe — ссылки на задачи в тексте события: ключ (в том числе прежний) или «#номер».
var refTokenRe = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]*-\d+\b|#\d+\b`)

// hiddenView помнит, что невидимо принципалу: проекты и уже разобранные ссылки.
type hiddenView struct {
	s      *Store
	ctx    context.Context
	hidden []string        // ключи невидимых проектов (нижний регистр)
	pref   map[string]bool // префиксы видимых проектов (верхний регистр)
	seen   map[string]bool
}

func (s *Store) newHiddenView(ctx context.Context) (*hiddenView, error) {
	h := &hiddenView{s: s, ctx: ctx, pref: map[string]bool{}, seen: map[string]bool{}}
	rows, err := s.DB.QueryContext(ctx, `SELECT key, prefix FROM projects`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, pfx string
		if err := rows.Scan(&k, &pfx); err != nil {
			return nil, err
		}
		if canSee(ctx, k) {
			h.pref[strings.ToUpper(pfx)] = true
		} else {
			h.hidden = append(h.hidden, strings.ToLower(k))
		}
	}
	return h, rows.Err()
}

// hides — в тексте события названа задача, которую не удалось сопоставить с видимой (отказ
// закрытый: неразобранная ссылка тоже скрывает событие), или невидимый проект.
func (h *hiddenView) hides(ctx context.Context, text string) bool {
	for _, tok := range refTokenRe.FindAllString(text, -1) {
		bad, ok := h.seen[tok]
		if !ok {
			id, err := ResolveRef(ctx, h.s.DB, tok)
			bad = err != nil || h.s.CanSeeTask(h.ctx, id) != nil
			// прежний ключ видимой задачи может нести префикс скрытого проекта
			if i := strings.LastIndexByte(tok, '-'); !bad && i > 0 && !h.pref[strings.ToUpper(tok[:i])] {
				bad = true
			}
			h.seen[tok] = bad
		}
		if bad {
			return true
		}
	}
	if movesProject(text) {
		low := strings.ToLower(text)
		for _, k := range h.hidden {
			if strings.Contains(low, k) {
				return true
			}
		}
	}
	return false
}

// movesProject — событие смены проекта («Проект: A → B» или «Project: …» на любом языке каталога).
func movesProject(text string) bool {
	for _, l := range i18n.Langs {
		if strings.HasPrefix(text, i18n.Tr(l, "fld.h.Project")+":") {
			return true
		}
	}
	return false
}

// RedactLog убирает события, в тексте которых названа невидимая задача или проект (связи,
// переносы, смена ключа): ключ и заголовок чужой задачи не должны пережить скрытие.
func (s *Store) RedactLog(ctx context.Context, entries []Entry) []Entry {
	if PrincipalOf(ctx) == nil || IsAdmin(ctx) {
		return entries
	}
	h, err := s.newHiddenView(ctx)
	if err != nil {
		return nil
	}
	out := entries[:0:0]
	for _, e := range entries {
		if e.Kind != "event" || !h.hides(ctx, e.Text) {
			out = append(out, e)
		}
	}
	return out
}

// checkPatchTargets — правка не должна дотянуться до того, чего принципал не видит или не может
// писать: проект назначения и новый родитель. Отказ тот же, что у несуществующего.
func (s *Store) checkPatchTargets(ctx context.Context, p Patch) error {
	if PrincipalOf(ctx) == nil {
		return nil
	}
	if p.Project != nil {
		if v := strings.TrimSpace(*p.Project); v != "" {
			if err := requireWrite(ctx, v); err != nil {
				return err
			}
		}
	}
	if p.Parent != nil && strings.TrimSpace(*p.Parent) != "" {
		id, err := s.Resolve(ctx, *p.Parent)
		if err != nil {
			return err
		}
		return s.canWriteTask(ctx, id)
	}
	return nil
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// VisLit — то же, что visSQL, но ключи вписаны литералами (они по схеме — слаги): для запросов, где
// аргументы неудобно протаскивать. Ключ не из слага отбрасывается — виден меньше, а не больше.
func VisLit(ctx context.Context, col string) string {
	keys := visibleProjects(ctx)
	if keys == nil {
		return ""
	}
	var q []string
	for _, k := range keys {
		if slugRe.MatchString(k) {
			q = append(q, "'"+k+"'")
		}
	}
	if len(q) == 0 {
		return "1 = 0"
	}
	return col + " IN (" + strings.Join(q, ",") + ")"
}

// AndVis — « AND условие» или пусто.
func AndVis(ctx context.Context, col string) string {
	if c := VisLit(ctx, col); c != "" {
		return " AND " + c
	}
	return ""
}

func AndVisTags(ctx context.Context) string {
	if c := VisLit(ctx, "project"); c != "" {
		return " AND g.task_id IN (SELECT id FROM tasks WHERE " + c + ")"
	}
	return ""
}

// VersionVis — фильтр версий по видимым проектам в запросе, где версии — v с задачами t.
func VersionVis(ctx context.Context) string {
	if c := VisLit(ctx, "v.project"); c != "" {
		return " WHERE " + c
	}
	return ""
}

func VersionVis2(ctx context.Context) string {
	if c := VisLit(ctx, "project"); c != "" {
		return " WHERE " + c
	}
	return ""
}

func AndTaskVis(ctx context.Context) string {
	if c := VisLit(ctx, "project"); c != "" {
		return " AND m.task_id IN (SELECT id FROM tasks WHERE " + c + ")"
	}
	return ""
}

// CheckProject — проект есть и виден читающему; иначе NotFound. Остаток для чтений ленты и отчётов, пока их домены
// не перенесены.
func (s *Store) CheckProject(ctx context.Context, key string) error {
	if !canSee(ctx, key) {
		return hiddenProject(key)
	}
	ok, err := s.ProjectRepo().ProjectExists(ctx, key)
	if err != nil {
		return err
	}
	if !ok {
		return hiddenProject(key)
	}
	return nil
}
