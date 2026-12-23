package store

// Применение доступа (DOSKA-174) к запросам хранилища: принципал лежит в контексте
// (issue/principal.go), общий токен и внутренние вызовы без него видят всё.

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Принципал — модель прав в internal/issue (principal.go); здесь короткие имена для запросов хранилища. Решение,
// кто что видит, принадлежит модели; хранилище лишь строит из него условие SQL.

func PrincipalOf(ctx context.Context) *issue.Principal { return issue.PrincipalOf(ctx) }

func canSee(ctx context.Context, project string) bool { return issue.CanSee(ctx, project) }

// IsAdmin — права администратора у читающего или запрос без проверок.
func IsAdmin(ctx context.Context) bool { return issue.WriterOf(ctx).IsAdmin() }

// visibleProjects — единственный источник условий видимости (VisSQL, VisLit, visPart): ключи видимых проектов, nil —
// ограничений нет.
func visibleProjects(ctx context.Context) []string { return issue.WriterOf(ctx).VisibleKeys() }

// orNoProject — видны и задачи без проекта: в tasks у них NULL, в срезах потока — пустая строка из списка ключей.
func orNoProject(keys []string) bool { return slices.Contains(keys, issue.NoProject) }

// VisSQL — условие «проект в col виден»; пусто, если ограничений нет.
func VisSQL(ctx context.Context, col string) (string, []any) {
	cond, args := visKeys(ctx, col)
	hidden := issue.HiddenProject(ctx)
	if hidden == "" {
		return cond, args
	}
	not := "(" + col + " IS NULL OR " + col + " <> ?)"
	if cond != "" {
		not = cond + " AND " + not
	}
	return not, append(args, hidden)
}

func visKeys(ctx context.Context, col string) (string, []any) {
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
	in := col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",") + ")"
	if orNoProject(keys) {
		in = "(" + in + " OR " + col + " IS NULL)"
	}
	return in, args
}

// CanSeeTask — задача существует и видна; для невидимой — тот же 404, что для несуществующей.
func (s *Store) CanSeeTask(ctx context.Context, id int64) error {
	if issue.WriterOf(ctx) == nil {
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

func hiddenProject(p string) error { return i18n.NotFound("err.nf.project", p) }

// WhoFor — чьи уведомления и сводку показывать: вошедший пользователь видит только свои
// (владелец — под своей подписью из справочника).
func WhoFor(ctx context.Context, who string) string {
	if p := PrincipalOf(ctx); p != nil && !p.Owner {
		return p.Name
	}
	return who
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

// unresolved — ссылка не ведёт к видимой задаче; сбой чтения — ошибка, а не «не нашлось».
func (h *hiddenView) unresolved(ctx context.Context, tok string) (bool, error) {
	id, err := ResolveRef(ctx, h.s.DB, tok)
	if err == nil {
		err = h.s.CanSeeTask(h.ctx, id)
	}
	if errors.Is(err, i18n.ErrNotFound) || errors.Is(err, i18n.ErrInvalid) {
		return true, nil
	}
	return false, err
}

// hides — в тексте события названа задача, которую не удалось сопоставить с видимой (отказ
// закрытый: неразобранная ссылка тоже скрывает событие), или невидимый проект.
func (h *hiddenView) hides(ctx context.Context, text string) (bool, error) {
	for _, tok := range refTokenRe.FindAllString(text, -1) {
		bad, ok := h.seen[tok]
		if !ok {
			var err error
			if bad, err = h.unresolved(ctx, tok); err != nil {
				return false, err
			}
			// прежний ключ видимой задачи может нести префикс скрытого проекта
			if i := strings.LastIndexByte(tok, '-'); !bad && i > 0 && !h.pref[strings.ToUpper(tok[:i])] {
				bad = true
			}
			h.seen[tok] = bad
		}
		if bad {
			return true, nil
		}
	}
	if movesProject(text) {
		low := strings.ToLower(text)
		for _, k := range h.hidden {
			if strings.Contains(low, k) {
				return true, nil
			}
		}
	}
	return false, nil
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
// При сбое чтения записей нет ни одной: неполный журнал выдал бы сбой за скрытие.
func (s *Store) RedactLog(ctx context.Context, entries []Entry) ([]Entry, error) {
	if issue.SeesAll(ctx) {
		return entries, nil
	}
	h, err := s.newHiddenView(ctx)
	if err != nil {
		return nil, err
	}
	out := entries[:0:0]
	for _, e := range entries {
		if e.Kind == "event" {
			hidden, err := h.hides(ctx, e.Text)
			if err != nil {
				return nil, err
			}
			if hidden {
				continue
			}
		}
		out = append(out, e)
	}
	return out, nil
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// VisLit — то же, что visSQL, но ключи вписаны литералами (они по схеме — слаги): для запросов, где
// аргументы неудобно протаскивать. Ключ не из слага отбрасывается — виден меньше, а не больше.
func VisLit(ctx context.Context, col string) string {
	cond := visLitKeys(ctx, col)
	hidden := issue.HiddenProject(ctx)
	if hidden == "" || !slugRe.MatchString(hidden) {
		return cond
	}
	not := "(" + col + " IS NULL OR " + col + " <> '" + hidden + "')"
	if cond != "" {
		not = cond + " AND " + not
	}
	return not
}

func visLitKeys(ctx context.Context, col string) string {
	keys := visibleProjects(ctx)
	if keys == nil {
		return ""
	}
	var q []string
	for _, k := range keys {
		if k == issue.NoProject || slugRe.MatchString(k) {
			q = append(q, "'"+k+"'")
		}
	}
	if len(q) == 0 {
		return "1 = 0"
	}
	in := col + " IN (" + strings.Join(q, ",") + ")"
	if orNoProject(keys) {
		in = "(" + in + " OR " + col + " IS NULL)"
	}
	return in
}

// AndVis — « AND условие» или пусто.
func AndVis(ctx context.Context, col string) string {
	if c := VisLit(ctx, col); c != "" {
		return " AND " + c
	}
	return ""
}

func AndTaskVis(ctx context.Context) string {
	if c := VisLit(ctx, "project"); c != "" {
		return " AND m.task_id IN (SELECT id FROM tasks WHERE " + c + ")"
	}
	return ""
}
