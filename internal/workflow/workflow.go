package workflow

import (
	"fmt"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// category — категория статусов: ключ, подпись и цвет колонки общей доски.
type category struct{ Key, Label, Color string }

// Категории статусов. Порядок — порядок колонок общей доски. Подписи — из каталога
// (cat.<ключ>) на языке по умолчанию; второго списка в коде нет.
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

// CategoryViews — категории для клиентов (/api/meta, процесс): ключ, подпись на
// языке lang и цвет, в порядке колонок доски.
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

// IsClosed — категория закрытой задачи: блокером она больше не считается,
// done_at у неё проставлен, через ARCHIVE_DAYS она уходит в архив.
func IsClosed(cat string) bool { return cat == "done" || cat == "cancelled" }

// WStatus — статус процесса.
type WStatus struct {
	// ID — номер статуса: по нему во входе правки процесса смена ключа отличается от «удалить и добавить».
	ID int64 `json:"-"`
	Key      string `json:"key"`
	Label    string `json:"label"`
	Color    string `json:"color"`
	Category string `json:"category"`
	WIP      *int   `json:"wip,omitempty"`
	// WaitsOwner — задача в этом статусе ждёт владельца (дашборд «ждут меня»).
	// Только у статусов категории waiting.
	WaitsOwner bool `json:"waits_owner,omitempty"`
	// Queue — очередь: задача взята в работу (спринт), но её ещё никто не начал (To
	// Do). Только у статусов категории active.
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
// ReachesCategory — есть ли из from один разрешённый шаг в статус категории cat.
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

// InitialStatus — статус, в который встаёт новая задача: первый статус
// категории backlog. Шов под initial_status правил процесса.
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

// SprintEnterStatus — статус, в который встаёт задача из бэклога, получив спринт: первый active
// с Queue, куда процесс пускает из from. "" — такого нет, статус не меняется.
func (w *Workflow) SprintEnterStatus(from string) string {
	for _, st := range w.Statuses {
		if st.Category == "active" && st.Queue && w.CanMove(from, st.Key) {
			return st.Key
		}
	}
	return ""
}

// EntryStatuses — в каких статусах задачу можно завести: первым тот, в который она встаёт сама (inSprint — сразу
// в спринте), за ним прочие начальные и те, куда из первого пускает один переход. Закрытых нет.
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

// SprintLeaveStatus — статус, в который уходит задача при снятии со спринта:
// первый backlog, куда процесс пускает из from.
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

// TransitionErr — отказ с перечнем разрешённого: агенту и интерфейсу сразу
// видно, куда можно.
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

// UnknownStatusErr — статуса нет в процессе: перечисляем, какие есть.
func (w *Workflow) UnknownStatusErr(key string) error {
	return i18n.Invalid("err.wf.status_unknown", key, w.Name, StatusNames(w.Statuses))
}

// Роли статусов процесса.
const (
	RoleProgress    = "progress"     // active, не очередь, не ревью
	roleQueue       = "queue"        // active с флагом очереди
	RoleReview      = "review"       // active с ключом ревью
	RoleWaitsOwner  = "waits_owner"  // waiting с флагом «ждёт владельца»
	RoleWaitsDevice = "waits_device" // waiting без этого флага
)

// reviewStatusKey — ключ статуса «на ревью»; подпись («Ревью», «CR») ничего не решает.
// Единственное место, где движок знает ключ «ревью»; читает его только statusRole.
const reviewStatusKey = "review"

// StatusRole — роль статуса по ключу, категории и флагам; "" — у статуса нет роли
// (backlog, done, cancelled). Ревью сильнее очереди.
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

// StatusRoles — ключи статусов процесса по ролям, в порядке процесса.
type StatusRoles map[string][]string

// Roles раскладывает статусы процесса по ролям.
func (w *Workflow) Roles() StatusRoles {
	r := StatusRoles{}
	for _, st := range w.Statuses {
		if role := StatusRole(st.Key, st.Category, st.Queue, st.WaitsOwner); role != "" {
			r[role] = append(r[role], st.Key)
		}
	}
	return r
}

// Keys — ключи роли. У роли «ревью» без статусов остаётся ключ движка.
func (r StatusRoles) Keys(role string) []string {
	if ks := r[role]; len(ks) > 0 || role != RoleReview {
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
