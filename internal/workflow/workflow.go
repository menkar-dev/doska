package workflow

import (
	"fmt"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

type category struct{ Key, Label, Color string }

// Порядок — порядок колонок общей доски. Подписи — только из каталога (cat.<ключ>).
var Categories = func() []category {
	rows := [][2]string{
		{"backlog", "#868e96"}, {"active", "#3b5bdb"}, {"waiting", "#b54708"},
		{"done", "#2b8a3e"}, {"cancelled", "#adb5bd"},
	}
	out := make([]category, len(rows))
	for i, r := range rows {
		out[i] = category{r[0], i18n.Tr(i18n.DefaultLng, "cat."+r[0]), r[1]}
	}
	return out
}()

func CategoryColor(c string) string {
	for _, x := range Categories {
		if x.Key == c {
			return x.Color
		}
	}
	return ""
}

// в порядке колонок доски
func CategoryViews(lang string) []map[string]string {
	out := make([]map[string]string, len(Categories))
	for i, c := range Categories {
		out[i] = map[string]string{"key": c.Key, "label": i18n.Tr(lang, "cat."+c.Key), "color": c.Color}
	}
	return out
}

func CategoryLabel(c string) string {
	for _, x := range Categories {
		if x.Key == c {
			return x.Label
		}
	}
	return c
}

func ValidCategory(c string) bool {
	for _, x := range Categories {
		if x.Key == c {
			return true
		}
	}
	return false
}

// done_at проставлен, блокером не считается, через ARCHIVE_DAYS уходит в архив
func IsClosed(cat string) bool { return cat == "done" || cat == "cancelled" }

type WStatus struct {
	// по нему смена ключа отличается от «удалить и добавить»
	ID       int64  `json:"-"`
	Key      string `json:"key"`
	Label    string `json:"label"`
	Color    string `json:"color"`
	Category string `json:"category"`
	WIP      *int   `json:"wip,omitempty"`
	// только у категории waiting
	WaitsOwner bool `json:"waits_owner,omitempty"`
	// Взята в спринт, но не начата; только у категории active.
	Queue bool `json:"queue,omitempty"`
}

type Transition struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Transitions пуст — переходы свободны.
type Workflow struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	Default     bool         `json:"default"`
	Statuses    []WStatus    `json:"statuses"`
	Transitions []Transition `json:"transitions"`
	Projects    []string     `json:"projects"`
	UpdatedAt   string       `json:"updated_at"`
	// set for the private columns of a simple project
	Project string `json:"project,omitempty"`
}

func (w *Workflow) Status(key string) *WStatus {
	for i := range w.Statuses {
		if w.Statuses[i].Key == key {
			return &w.Statuses[i]
		}
	}
	return nil
}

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

// без самого from
func (w *Workflow) AllowedFrom(from string) []WStatus {
	var out []WStatus
	for _, s := range w.Statuses {
		if s.Key != from && w.CanMove(from, s.Key) {
			out = append(out, s)
		}
	}
	return out
}

// один разрешённый шаг из from в статус категории cat
func (w *Workflow) ReachesCategory(from, cat string) bool {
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

// первый статус категории backlog; у своих колонок проекта — первая незакрытая колонка
func (w *Workflow) InitialStatus() *WStatus {
	if w.Project != "" {
		for i := range w.Statuses {
			if !IsClosed(w.Statuses[i].Category) {
				return &w.Statuses[i]
			}
		}
	}
	return w.FirstOf("backlog")
}

// для текста отказа
func (w *Workflow) InitialStatuses() []WStatus {
	var out []WStatus
	for _, x := range w.Statuses {
		if x.Category == "backlog" {
			out = append(out, x)
		}
	}
	return out
}

// первый active с Queue, куда пускает процесс; "" — статус не меняется
func (w *Workflow) SprintEnterStatus(from string) string {
	for _, st := range w.Statuses {
		if st.Category == "active" && st.Queue && w.CanMove(from, st.Key) {
			return st.Key
		}
	}
	return ""
}

// OutOfSprint: no issue of a sprint may stand in this status, as entering a sprint moves it on. Not so in a simple project.
func (w *Workflow) OutOfSprint(st *WStatus) bool {
	return w.Project == "" && st.Category == "backlog" && w.SprintEnterStatus(st.Key) != ""
}

// SprintQueue: the process has no queue to move an issue to from this backlog status, so the status is the queue itself:
// an issue stands in it inside a sprint and outside one. Not so in a simple project, whose sprints go on unseen.
func (w *Workflow) SprintQueue(st *WStatus) bool {
	return w.Project == "" && st.Category == "backlog" && w.SprintEnterStatus(st.Key) == ""
}

// NoQueue: a sprint takes a new issue of the process as it is, in the status it was created in.
func (w *Workflow) NoQueue() bool {
	st := w.InitialStatus()
	return st != nil && w.SprintQueue(st)
}

// Statuses a new issue may be created in; the one it lands in by itself comes first.
func (w *Workflow) EntryStatuses(inSprint bool) []WStatus {
	first := w.InitialStatus()
	if first == nil {
		return nil
	}
	entered := false
	if inSprint {
		if st := w.Status(w.SprintEnterStatus(first.Key)); st != nil {
			first, entered = st, true
		}
	}
	out := []WStatus{*first}
	for _, s := range w.Statuses {
		if s.Key == first.Key || IsClosed(s.Category) || (entered && s.Category == "backlog") {
			continue
		}
		if s.Category == "backlog" || w.CanMove(first.Key, s.Key) {
			out = append(out, s)
		}
	}
	return out
}

// первый backlog, куда пускает процесс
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

// Очередь, через которую начатая уходит в бэклог, когда прямого пути нет; "" — такой нет.
func (w *Workflow) SprintLeaveVia(from string) (via, to string) {
	for _, st := range w.Statuses {
		if st.Category == "active" && st.Queue && st.Key != from && w.CanMove(from, st.Key) {
			if back, _ := w.SprintLeaveStatus(st.Key); back != "" {
				return st.Key, back
			}
		}
	}
	return "", ""
}

// тот же ключ, иначе первый статус той же категории, иначе первый бэклог
func (w *Workflow) MapTo(from WStatus) string {
	if s := w.Status(from.Key); s != nil {
		return s.Key
	}
	return w.MapByCategory(from)
}

// MapByCategory is MapTo that pays no attention to the key.
func (w *Workflow) MapByCategory(from WStatus) string {
	if s := w.FirstOf(from.Category); s != nil {
		return s.Key
	}
	// ожидание ↔ работа, готово ↔ отменено, иначе бэклог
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

func StatusNames(ss []WStatus) string {
	if len(ss) == 0 {
		return "nowhere"
	}
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = fmt.Sprintf("«%s» (%s)", s.Label, s.Key)
	}
	return strings.Join(parts, ", ")
}

// отказ перечисляет разрешённое
func (w *Workflow) TransitionErr(from, to string) error {
	fl, tl := from, to
	if s := w.Status(from); s != nil {
		fl = s.Label
	}
	if s := w.Status(to); s != nil {
		tl = s.Label
	}
	return i18n.Invalid("err.wf.transition",
		w.Name, fl, tl, fl, StatusNames(w.AllowedFrom(from)))
}

func (w *Workflow) UnknownStatusErr(key string) error {
	return i18n.Invalid("err.wf.status_unknown", key, w.Name, StatusNames(w.Statuses))
}

const (
	RoleProgress    = "progress"     // active, не очередь, не ревью
	roleQueue       = "queue"        // active с флагом очереди
	RoleReview      = "review"       // active с ключом ревью
	RoleWaitsOwner  = "waits_owner"  // waiting с флагом «ждёт решения»
	RoleWaitsDevice = "waits_device" // waiting без этого флага
)

// Подпись («Ревью», «CR») ничего не решает; единственное место, где движок знает этот ключ.
const reviewStatusKey = "review"

// "" — нет роли (backlog, done, cancelled). Ревью сильнее очереди.
func StatusRole(key, category string, queue, waitsOwner bool) string {
	switch category {
	case "active":
		switch {
		case key == reviewStatusKey:
			return RoleReview
		case queue:
			return roleQueue
		}
		return RoleProgress
	case "waiting":
		if waitsOwner {
			return RoleWaitsOwner
		}
		return RoleWaitsDevice
	}
	return ""
}

type StatusRoles map[string][]string

func (w *Workflow) Roles() StatusRoles {
	r := StatusRoles{}
	for _, st := range w.Statuses {
		if role := StatusRole(st.Key, st.Category, st.Queue, st.WaitsOwner); role != "" {
			r[role] = append(r[role], st.Key)
		}
	}
	return r
}

// у роли «ревью» без статусов остаётся ключ движка
func (r StatusRoles) Keys(role string) []string {
	if ks := r[role]; len(ks) > 0 || role != RoleReview {
		return ks
	}
	return []string{reviewStatusKey}
}

func (r StatusRoles) First(role string) string {
	if ks := r[role]; len(ks) > 0 {
		return ks[0]
	}
	return ""
}
