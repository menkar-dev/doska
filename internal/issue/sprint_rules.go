package issue

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила спринта без базы: имя, поля правки, даты старта, имя хвостового спринта, выбор места для хвоста.

// SprintNameMax — предел имени спринта, как в CHECK таблицы sprints.
const SprintNameMax = 60

// sprintGoalMax — предел цели спринта в байтах строки.
const sprintGoalMax = 2000

// sprintDefaultDays — длина спринта, если конец не задан.
const sprintDefaultDays = 14

// continuedSuffix — самый длинный суффикс имени хвостового спринта; основа укорачивается под него.
const continuedSuffix = " (continued 999)"

// ReservedName — слова, которыми в fix_version, sprint и move_to выбирают место: не имя.
func ReservedName(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "backlog", "next", "new", "none", "active", "-", "—", "0":
		return true
	}
	return false
}

// CheckSprintName — имя без пробелов по краям: непустое, не длиннее предела, не число и не зарезервированное слово.
func CheckSprintName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", i18n.Invalid("err.sprint.empty_name")
	}
	if n := utf8.RuneCountInString(v); n > SprintNameMax {
		return "", i18n.Invalid("err.sprint.name_long", n, SprintNameMax)
	}
	if _, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
		return "", i18n.Invalid("err.sprint.name_digits", v, strings.TrimPrefix(v, "#"))
	}
	if ReservedName(v) {
		return "", i18n.Invalid("err.sprint.name_reserved", v)
	}
	return v, nil
}

// SprintNames — чтения для подбора имени.
type SprintNames interface {
	SprintCount(ctx context.Context) (int, error)
	SprintNameTaken(ctx context.Context, name string, except int64) (bool, error)
}

// NextSprintName — первое свободное «Sprint N» начиная с числа спринтов + 1:
// после удаления запланированного счёт мог совпасть с занятым именем.
func NextSprintName(ctx context.Context, q SprintNames) string {
	n, _ := q.SprintCount(ctx)
	for n++; ; n++ {
		name := fmt.Sprintf("Sprint %d", n)
		if taken, _ := q.SprintNameTaken(ctx, name, 0); !taken {
			return name
		}
	}
}

func checkSprintSeen(sp *Sprint, seen map[string]string) error {
	capacity := ""
	if sp.Capacity != nil {
		capacity = strconv.Itoa(*sp.Capacity)
	}
	return CheckSeen(seen, map[string]string{"name": sp.Name, "goal": sp.Goal, "start_date": sp.StartDate,
		"end_date": sp.EndDate, "capacity": capacity})
}

// SprintChanges переносит цель, даты и ёмкость из in в sp с проверкой; возвращает события журнала об изменениях.
func SprintChanges(sp *Sprint, in SprintInput) ([]i18n.M, error) {
	var ch []i18n.M
	if in.Goal != nil {
		g := strings.TrimSpace(*in.Goal)
		if len(g) > sprintGoalMax {
			return nil, i18n.Invalid("err.sprint.goal_long")
		}
		if g != sp.Goal {
			ch = append(ch, Ev("ev.sp_goal"))
			sp.Goal = g
		}
	}
	for _, d := range []struct {
		in   *string
		cur  *string
		what string
	}{{in.StartDate, &sp.StartDate, "ev.sp_start"}, {in.EndDate, &sp.EndDate, "ev.sp_end"}} {
		if d.in == nil {
			continue
		}
		v := strings.TrimSpace(*d.in)
		if err := CheckDue(v); err != nil {
			return nil, i18n.Invalid("err.sprint.date", v)
		}
		if v != *d.cur {
			ch = append(ch, Ev(d.what, OptStr(*d.cur), OptStr(v)))
			*d.cur = v
		}
	}
	if sp.StartDate != "" && sp.EndDate != "" && sp.StartDate > sp.EndDate {
		return nil, i18n.Invalid("err.sprint.start_after_end", sp.StartDate, sp.EndDate)
	}
	if in.Capacity != nil {
		var v *int
		if *in.Capacity < 0 || *in.Capacity > 1000 {
			return nil, i18n.Invalid("err.sprint.capacity", *in.Capacity)
		}
		if *in.Capacity > 0 {
			c := *in.Capacity
			v = &c
		}
		if OptInt(v) != OptInt(sp.Capacity) {
			ch = append(ch, Ev("ev.sp_cap", OptInt(sp.Capacity), OptInt(v)))
			sp.Capacity = v
		}
	}
	return ch, nil
}

// CheckSprintWritable — спринт не закрыт: у закрытого состав и поля заморожены.
func CheckSprintWritable(sp *Sprint) error {
	if sp.State == "closed" {
		return i18n.Invalid("err.sprint.closed_unchangeable", sp.Name, sp.CompletedAt)
	}
	return nil
}

// CheckRunningEdit — у идущего спринта начало — факт, а конец обязателен: иначе
// burndown начинался бы в будущем или схлопывался в один день.
func CheckRunningEdit(sp *Sprint, in SprintInput) error {
	if sp.State != "active" {
		return nil
	}
	if in.StartDate != nil && strings.TrimSpace(*in.StartDate) != sp.StartDate {
		return i18n.Invalid("err.sprint.start_locked", sp.Name, sp.StartDate)
	}
	if in.EndDate != nil && strings.TrimSpace(*in.EndDate) == "" {
		return i18n.Invalid("err.sprint.need_end", sp.Name)
	}
	return nil
}

// StartDates подставляет даты старта: начало не позже сегодня (старт раньше плановой даты — сегодня,
// иначе burndown начинался бы в будущем), конец — через две недели от начала.
func StartDates(sp *Sprint, today string) error {
	if sp.StartDate == "" || sp.StartDate > today {
		sp.StartDate = today
	}
	if sp.EndDate == "" {
		t, _ := time.Parse(DateLayout, sp.StartDate)
		sp.EndDate = t.AddDate(0, 0, sprintDefaultDays).Format(DateLayout)
	}
	if sp.EndDate < sp.StartDate {
		return i18n.Invalid("err.sprint.end_before_start", sp.EndDate, sp.StartDate)
	}
	return nil
}

// ContinuedName — имя хвостового спринта «<имя> (continued)», а при занятом — «(continued N)».
// Основа укорачивается: имя обязано влезть в SprintNameMax, иначе CHECK базы давал 500.
func ContinuedName(name string, taken func(string) (bool, error)) (string, error) {
	base := name
	if r := []rune(base); len(r) > SprintNameMax-len([]rune(continuedSuffix)) {
		base = strings.TrimSpace(string(r[:SprintNameMax-len([]rune(continuedSuffix))-1])) + "…"
	}
	out := base + " (continued)"
	for i := 2; ; i++ {
		busy, err := taken(out)
		if err != nil {
			return "", err
		}
		if !busy {
			return out, nil
		}
		out = fmt.Sprintf("%s (continued %d)", base, i)
	}
}

// TailChoice — куда уходит незакрытое при завершении спринта.
type TailChoice int

const (
	TailAsk      TailChoice = iota // выбора нет: отказ со списком
	TailBacklog                    // вне спринта
	TailNext                       // ближайший запланированный
	TailNew                        // новый спринт
	TailExplicit                   // номер или имя запланированного
)

// ParseTailChoice разбирает move_to.
func ParseTailChoice(moveTo string) TailChoice {
	switch strings.ToLower(strings.TrimSpace(moveTo)) {
	case "":
		return TailAsk
	case "backlog", "none":
		return TailBacklog
	case "next":
		return TailNext
	case "new":
		return TailNew
	}
	return TailExplicit
}

// AskTail — отказ «есть незавершённые, выбор не сделан»: подсказка называет ближайший запланированный спринт.
func AskTail(sp *Sprint, open []Ref, next *Sprint) error {
	var hint any = i18n.Key("err.sprint.hint_base")
	if next != nil {
		hint = i18n.M{Key: "err.sprint.hint_next", Args: []any{next.Name, hint}}
	}
	return NewConfirmError(open, len(open), "err.sprint.unfinished_choose", sp.Name, len(open), hint)
}

// CheckTailTarget — спринт, куда уходит хвост, запланирован, а не идёт и не закрыт.
func CheckTailTarget(target *Sprint) error {
	if target.State != "planned" {
		return i18n.Invalid("err.sprint.not_planned", target.Name)
	}
	return nil
}

// CheckDeletable — удалять можно только запланированный спринт.
func CheckDeletable(sp *Sprint) error {
	if sp.State != "planned" {
		return i18n.Invalid("err.sprint.delete_running", sp.Name)
	}
	return nil
}

// AskDeleteConfirm — задачи в спринте есть, а число подтверждения не совпало с ними.
func AskDeleteConfirm(sp *Sprint, tasks []Ref, confirm int) error {
	if len(tasks) > 0 && confirm != len(tasks) {
		return NewConfirmError(tasks, len(tasks), "err.sprint.delete_confirm", sp.Name, len(tasks), len(tasks))
	}
	return nil
}

// SprintDetached — событие задаче, которую переоткрыли и вынули из закрытого спринта; why — причина, если она есть.
func SprintDetached(name string, why i18n.M) i18n.M {
	if why.Key == "" {
		return Ev("ev.sprint_detached", name)
	}
	return Ev("ev.sprint_detached_why", name, why)
}
