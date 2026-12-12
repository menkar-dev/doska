package issue

import (
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Placed — где задача стоит: статус, категория и спринт, на которых держится правило «спринт ⇔ статус».
type Placed struct {
	Status, StatusLabel, Category, SprintState string
	Handle                                     string
}

// SprintMoveStatus — правило «спринт ⇔ статус», одно на все пути (интерфейс, REST, MCP,
// пакет, создание); вызывается, когда спринт сменился, а статус явно не задан. Задача
// из бэклога с новым спринтом встаёт в первый active-статус, куда пускает процесс;
// со снятым спринтом уходит в бэклог по правилам процесса; из идущего спринта
// сделанную не вынуть. "" — статус не меняется.
func SprintMoveStatus(wf *workflow.Workflow, t Placed, to *int64) (string, error) {
	if workflow.IsClosed(t.Category) {
		if t.SprintState == "active" {
			return "", i18n.Invalid("err.sprint.finished_stays", t.Handle, t.StatusLabel)
		}
		return "", nil
	}
	if to != nil {
		if t.Category != "backlog" {
			return "", nil
		}
		// Только очередь (To Do — взята, но не начата): работу правило
		// не начинает. Процесс без статуса-очереди оставляет статус как есть.
		return wf.SprintEnterStatus(t.Status), nil
	}
	if t.Category == "backlog" {
		return "", nil
	}
	key, hint := wf.SprintLeaveStatus(t.Status)
	if key != "" {
		return key, nil
	}
	if hint != nil {
		return "", i18n.Invalid("err.sprint.move_first", t.Handle, t.StatusLabel, hint.Label)
	}
	return "", i18n.Invalid("err.sprint.no_way_back", t.Handle, t.StatusLabel)
}
