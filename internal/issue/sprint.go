package issue

import (
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// postponed: the sprint left for "next" answers under its own name.
func postponed(err error) error {
	if re, ok := err.(*RuledError); ok && re.Rules[0] == RuleSprintLeave {
		return ruled(RuleSprintPostpone, re.Err)
	}
	return err
}

type Placed struct {
	Status, StatusLabel, Category, SprintState string
	Handle                                     string
}

// Одно правило на все пути; вызывается, когда спринт сменился, а статус явно не задан. "" — статус не меняется.
func SprintMoveStatus(wf *workflow.Workflow, t Placed, to *int64) (string, error) {
	if workflow.IsClosed(t.Category) {
		if t.SprintState == "active" {
			return "", ruled(RuleSprintFinished, i18n.Invalid("err.sprint.finished_stays", t.Handle, t.StatusLabel))
		}
		return "", nil
	}
	// the sprint of a simple project goes on unseen: it never moves a card
	if wf.Project != "" {
		return "", nil
	}
	if to != nil {
		if t.Category != "backlog" {
			return "", nil
		}
		// Только очередь: работу правило не начинает.
		return wf.SprintEnterStatus(t.Status), nil
	}
	if t.Category == "backlog" {
		return "", nil
	}
	key, hint := wf.SprintLeaveStatus(t.Status)
	if key != "" {
		return key, nil
	}
	if _, back := wf.SprintLeaveVia(t.Status); back != "" {
		return back, nil
	}
	if hint != nil {
		return "", ruled(RuleSprintLeave, i18n.Invalid("err.sprint.move_first", t.Handle, t.StatusLabel, hint.Label))
	}
	return "", ruled(RuleSprintLeave, i18n.Invalid("err.sprint.no_way_back", t.Handle, t.StatusLabel))
}
