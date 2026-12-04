package main

// Страница задачи в духе YouTrack (DOSKA-54…56): основная колонка слева и
// панель полей справа. Здесь — то, что странице нужно сверх TaskDetail, и
// английские подписи интерфейса (DOSKA-37 переведёт их в каталог сообщений).
// Правка идёт обычным PATCH /api/tasks/{id} со всеми его проверками: сервер
// здесь ничего не решает за API, только готовит списки для выбора.

import (
	"context"
	"fmt"
	"hash/fnv"
	"html/template"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// issuePage — данные шаблона task.html.
type issuePage struct {
	common
	T            *TaskDetail
	Workflow     string     // имя процесса: подпись над разрешёнными переходами
	Assignees    []string   // кому можно назначить: владелец и известные имена
	TaskVersions []*Version // невыпущенные версии проекта и текущая задачи
	TaskSprints  []*Sprint  // открытые спринты проекта: идущий, затем запланированные по дате начала
	Parents      []*Task    // кандидаты в родители: эпики проекта или задачи для подзадачи
	Reporter     string     // кто завёл: автор первой записи журнала
	ReporterAt   string
	LastAuthor   string // автор последней записи журнала
	AttachMax    int64 // 0 — вложения выключены
	Activity     activity // лента: комментарии, история, время (DOSKA-56)
}

// issueData собирает страницу задачи.
func (a *app) issueData(ctx context.Context, c common, d *TaskDetail) *issuePage {
	p := &issuePage{common: c, T: d, AttachMax: a.attachMax(), Activity: buildActivity(d.Log, d.Worklog)}
	if wf, err := a.store.Workflow(ctx, d.WorkflowID); err == nil {
		p.Workflow = wf.Name
	}
	if len(d.Log) > 0 {
		first, last := d.Log[0], d.Log[len(d.Log)-1]
		p.Reporter, p.ReporterAt, p.LastAuthor = first.Author, first.At, last.Author
	}
	names, _ := a.store.Assignees(ctx)
	p.Assignees = append(p.Assignees, owner)
	for _, n := range names {
		if n != owner {
			p.Assignees = append(p.Assignees, n)
		}
	}
	if d.Project == "" {
		return p
	}
	if all, err := a.store.Versions(ctx, d.Project, true); err == nil {
		for _, v := range all {
			if v.Status == "unreleased" || (d.FixVersionID != nil && v.ID == *d.FixVersionID) {
				p.TaskVersions = append(p.TaskVersions, v)
			}
		}
	}
	// Закрытых нет: в закрытый спринт задачу не кладут. Порядок — sprintOrder:
	// идущий, затем запланированные по дате начала (без даты — в конце).
	p.TaskSprints, _ = a.store.Sprints(ctx, false)
	p.Parents = a.parentCandidates(ctx, d)
	return p
}

// parentCandidates — кого предложить в родители. У эпика родителя нет;
// подзадаче — открытые задачи, истории и баги проекта; остальным — открытые
// эпики проекта. Сервер всё равно проверит иерархию и циклы, а любой другой
// ключ можно ввести руками.
func (a *app) parentCandidates(ctx context.Context, d *TaskDetail) []*Task {
	if d.Type == "epic" {
		return nil
	}
	types := []string{"epic"}
	if d.Type == "subtask" {
		types = []string{"task", "story", "bug"}
	}
	list, err := a.store.List(ctx, Filter{Project: d.Project, Type: types,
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

// ---------- подписи и форматы интерфейса задачи ----------

var typeNamesEn = map[string]string{"task": "Task", "bug": "Bug", "story": "Story", "epic": "Epic", "subtask": "Subtask"}

func typeEn(t string) string {
	if v, ok := typeNamesEn[t]; ok {
		return v
	}
	return t
}

var catNamesEn = map[string]string{"backlog": "Backlog", "active": "In progress", "waiting": "Waiting", "done": "Done", "cancelled": "Cancelled"}

func catEn(c string) string {
	if v, ok := catNamesEn[c]; ok {
		return v
	}
	return c
}

// statusHint — пояснение к переходу в выборе статуса: что произойдёт.
func statusHint(category string) string {
	switch category {
	case "backlog":
		return "back to backlog"
	case "waiting":
		return "asks why"
	case "done":
		return "closes it"
	case "cancelled":
		return "asks why"
	}
	return ""
}

var priorityNamesEn = []string{"Critical", "High", "Normal", "Low"}

func priorityEn(p int) string {
	if p >= 0 && p < len(priorityNamesEn) {
		return priorityNamesEn[p]
	}
	return ""
}

// durEn — минуты как «2h 10m».
func durEn(mins int) string {
	h, m := mins/60, mins%60
	switch {
	case h == 0:
		return strconv.Itoa(m) + "m"
	case m == 0:
		return strconv.Itoa(h) + "h"
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

func hoursEn(h *float64) string {
	if h == nil {
		return ""
	}
	return durEn(hoursToMin(*h))
}

func sizeEn(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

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

// whenEn — «Dec 4, 08:51» (с годом, если не текущий).
func whenEn(stamp string) string {
	t, err := time.Parse(timeLayout, stamp)
	if err != nil {
		return stamp
	}
	t = t.In(time.Local)
	if t.Year() != time.Now().Year() {
		return t.Format("Jan 2, 2006 15:04")
	}
	return t.Format("Jan 2, 15:04")
}

// dateEn — «Dec 4, 2026».
func dateEn(d string) string {
	t, err := time.Parse(dateLayout, d)
	if err != nil {
		return d
	}
	return t.Format("Jan 2, 2006")
}

// agoEn — «4 min ago» по отметке времени журнала.
func agoEn(stamp string) string {
	t, err := time.Parse(timeLayout, stamp)
	if err != nil {
		return stamp
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		n := int(d.Hours())
		if n == 1 {
			return "1 hour ago"
		}
		return fmt.Sprintf("%d hours ago", n)
	case d < 7*24*time.Hour:
		n := int(d.Hours() / 24)
		if n == 1 {
			return "yesterday"
		}
		return fmt.Sprintf("%d days ago", n)
	}
	return "on " + whenEn(stamp)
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
	if name == owner {
		return "#3b5bdb"
	}
	h := fnv.New32a()
	h.Write([]byte(name))
	return avaColors[h.Sum32()%uint32(len(avaColors))]
}

// avatar — кружок с инициалами; у агента — скруглённый квадрат (форма, а не
// только цвет, отличает агента от человека).
func avatar(name string, large bool) template.HTML {
	if name == "" {
		return ""
	}
	cls := "yt-ava"
	if large {
		cls += " lg"
	}
	title := name
	if name != owner {
		cls += " agent"
		title += " (agent)"
	}
	return template.HTML(`<span class="` + cls + `" style="--a:` + avaColor(name) + `" title="` +
		template.HTMLEscapeString(title) + `" aria-hidden="true">` + template.HTMLEscapeString(initials(name)) + `</span>`)
}

func init() {
	for k, v := range (template.FuncMap{
		"typeEn":     typeEn,
		"catEn":      catEn,
		"statusHint": statusHint,
		"priorityEn": priorityEn,
		"durEn":      durEn,
		"hoursEn":    hoursEn,
		"sizeEn":     sizeEn,
		"fileKind":   fileKind,
		"whenEn":     whenEn,
		"dateEn":     dateEn,
		"emptyVal":   emptyVal,
		"agoEn":      agoEn,
		"ava":        avatar,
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
