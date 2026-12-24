package web

// Страница задачи: основная колонка и панель полей. Правка идёт обычным PATCH со всеми его
// проверками: сервер здесь только готовит списки для выбора.

import (
	"context"
	"hash/fnv"
	"html/template"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// issuePage — данные шаблона task.html.
type issuePage struct {
	common
	T            *store.TaskDetail
	Workflow     string                // имя процесса: подпись над разрешёнными переходами
	Assignees    []string              // кому можно назначить: владелец и известные имена
	TaskVersions []*service.VersionDTO // невыпущенные версии проекта и текущая задачи
	TaskSprints  []*service.SprintDTO  // открытые спринты проекта: идущий, затем запланированные по дате начала
	Parents      []*store.Task         // кандидаты в родители: эпики проекта или задачи для подзадачи
	Reporter     string                // кто завёл: автор первой записи журнала
	ReporterAt   string
	LastAuthor   string                 // автор последней записи журнала
	AttachMax    int64                  // 0 — вложения выключены
	Activity     store.ActivityView     // лента: комментарии, история, время
	Workflows    []service.WorkflowView // для диалога «New project» из выбора проекта
	Runs         *service.IssueRunsDTO  // запуск агента; nil — не прочитан
}

// SprintPast — задача прошла спринт, кроме нынешнего: есть что показать сверх поля «Спринт».
func (p *issuePage) SprintPast() bool {
	for _, s := range p.T.Sprints {
		if p.T.SprintID == nil || s.ID != *p.T.SprintID {
			return true
		}
	}
	return false
}

// issueData собирает страницу задачи.
func (a *app) issueData(ctx context.Context, c common, d *store.TaskDetail) *issuePage {
	p := &issuePage{common: c, T: d, AttachMax: a.attachMax(), Activity: store.BuildActivity(d.Log, d.Worklog)}
	if wf, err := a.svc.Workflows().Model(ctx, d.WorkflowID); err == nil {
		p.Workflow = wf.Name
	}
	if len(d.Log) > 0 {
		first, last := d.Log[0], d.Log[len(d.Log)-1]
		p.Reporter, p.ReporterAt, p.LastAuthor = first.Author, first.At, last.Author
	}
	p.Runs, _ = a.svc.Runs().ForSeen(ctx, d.ID, d.Project)
	names, _ := a.svc.Tasks().Assignees(ctx)
	p.Assignees = append(p.Assignees, store.Owner())
	for _, n := range names {
		if n != store.Owner() {
			p.Assignees = append(p.Assignees, n)
		}
	}
	p.Workflows = a.svc.Workflows().AdminViews(ctx)
	if d.Project == "" {
		return p
	}
	if all, err := a.svc.Versions().List(ctx, d.Project, true); err == nil {
		for _, v := range all {
			if v.Status == "unreleased" || (d.FixVersionID != nil && v.ID == *d.FixVersionID) {
				p.TaskVersions = append(p.TaskVersions, v)
			}
		}
	}
	// Закрытых нет: в закрытый спринт задачу не кладут. Порядок — sprintOrder:
	// идущий, затем запланированные по дате начала (без даты — в конце).
	p.TaskSprints, _ = a.svc.Sprints().List(ctx, false)
	p.Parents = a.parentCandidates(ctx, d)
	return p
}

// parentCandidates — кого предложить в родители. У эпика родителя нет; подзадаче —
// открытые задачи, истории и баги проекта; остальным — открытые эпики проекта.
func (a *app) parentCandidates(ctx context.Context, d *store.TaskDetail) []*store.Task {
	if d.Type == "epic" {
		return nil
	}
	types := []string{"epic"}
	if d.Type == "subtask" {
		types = []string{"task", "story", "bug"}
	}
	list, err := a.svc.Tasks().List(ctx, store.Filter{Project: d.Project, Type: types,
		Category: []string{"backlog", "active", "waiting"}, Sort: "rank", Limit: 200, ArchivedProject: true})
	if err != nil {
		return nil
	}
	out := list[:0]
	for _, t := range list {
		if t.ID != d.ID {
			out = append(out, t)
		}
	}
	return out
}

func typeEn(t string) string { return store.TypeLabel(t) }

func catEn(c string) string { return workflow.CategoryLabel(c) }

// fileKind — «png» из имени файла или типа содержимого.
func fileKind(name, mime string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 && i < len(name)-1 && len(name)-i <= 6 {
		return strings.ToLower(name[i+1:])
	}
	if i := strings.IndexByte(mime, '/'); i >= 0 {
		return mime[i+1:]
	}
	return "file"
}

// initials — две буквы для аватара: «claude-design» → «CD», «owner» → «OW».
func initials(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' || r == '.' || unicode.IsSpace(r) })
	var b []rune
	switch {
	case len(parts) >= 2:
		r1, _ := utf8.DecodeRuneInString(parts[0])
		r2, _ := utf8.DecodeRuneInString(parts[1])
		b = []rune{r1, r2}
	case len(parts) == 1:
		for _, r := range parts[0] {
			if len(b) == 2 {
				break
			}
			b = append(b, r)
		}
	default:
		return "?"
	}
	return strings.ToUpper(string(b))
}

// avaColors — цвета аватаров; владелец всегда синий, агенты — по хэшу имени.
var avaColors = []string{"#8146d8", "#b54708", "#0c8599", "#2b8a3e", "#c2255c", "#5f3dc4", "#e8590c", "#1971c2"}

func avaColor(name string) string {
	if name == store.Owner() {
		return "#3b5bdb"
	}
	h := fnv.New32a()
	h.Write([]byte(name))
	return avaColors[h.Sum32()%uint32(len(avaColors))]
}

// avatar — кружок с инициалами; у агента — скруглённый квадрат (форма, а не
// только цвет, отличает агента от человека).
func avatar(lang, name string, large bool) template.HTML {
	if name == "" {
		return ""
	}
	cls := "yt-ava"
	if large {
		cls += " lg"
	}
	title := name
	if name != store.Owner() {
		cls += " agent"
		title += i18n.Tr(lang, "pl.agent")
	}
	return template.HTML(`<span class="` + cls + `" style="--a:` + avaColor(name) + `" title="` +
		template.HTMLEscapeString(title) + `" aria-hidden="true">` + template.HTMLEscapeString(initials(name)) + `</span>`)
}

func init() {
	for k, v := range (template.FuncMap{
		"typeEn":     typeEn,
		"catEn":      catEn,
		"priorityEn": view.PriorityEn,
		"fileKind":   fileKind,
		"emptyVal":   store.EmptyVal,
	}) {
		funcs[k] = v
	}
}

// LinkCount — сколько связей в блоке «Links» (подзадачи — своим блоком).
func (p *issuePage) LinkCount() int {
	r := p.T.Relations
	n := len(r.Blocks) + len(r.BlockedBy) + len(r.RelatesTo) + len(r.Duplicates) + len(r.DuplicatedBy)
	if r.Parent != nil {
		n++
	}
	return n
}
