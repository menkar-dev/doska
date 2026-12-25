package issue

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Сценарии спринта: создание, правка, старт, завершение, удаление. Решения — здесь, хранилище
// за SprintUnit только читает и пишет строки; события журнала задач идут через Sink, журнал настроек — через Audit.
// Права (администратор) проверяет вызывающий — service.SprintService.

// SprintSubject — адресат записи журнала настроек о спринте.
func SprintSubject(id int64) string { return "sprint:" + strconv.FormatInt(id, 10) }

func insertSprint(ctx context.Context, u SprintUnit, in SprintInput, author string) (int64, error) {
	tx := u.SprintTx()
	name := ""
	if in.Name != nil {
		name = *in.Name
	}
	if strings.TrimSpace(name) == "" {
		name = NextSprintName(ctx, tx)
	}
	name, err := CheckSprintName(name)
	if err != nil {
		return 0, err
	}
	taken, err := tx.SprintNameTaken(ctx, name, 0)
	if err != nil {
		return 0, err
	}
	if taken {
		return 0, i18n.Conflict("err.conflict.sprint_exists", name)
	}
	sp := Sprint{}
	if _, err := SprintChanges(&sp, in); err != nil {
		return 0, err
	}
	id, err := tx.InsertSprint(ctx, name, sp)
	if err != nil {
		return 0, err
	}
	return id, u.Audit(ctx, author, SprintSubject(id), Ev("au.sprint_created", name))
}

// adoptMarked переводит отмеченные в тот спринт, что отвечает на `next`, той же правкой, что и вручную.
// Не новый: не пущенные правилами не должны перепрыгнуть ближайший.
func adoptMarked(ctx context.Context, u SprintUnit, author string) (Adopted, error) {
	var out Adopted
	tx := u.SprintTx()
	all, err := tx.NextMarked(ctx, false)
	if err != nil || len(all) == 0 {
		return out, err
	}
	seen, err := tx.NextMarked(ctx, true)
	if err != nil {
		return out, err
	}
	visible := map[int64]bool{}
	for _, t := range seen {
		visible[t.ID] = true
	}
	nearest, _, err := u.ResolveSprint(ctx, "next")
	if err != nil || nearest == nil {
		return out, err
	}
	into, err := LoadSprint(ctx, tx, *nearest)
	if err != nil {
		return out, err
	}
	tasks := u.Tasks()
	ref := strconv.FormatInt(into.ID, 10)
	for _, t := range all {
		cur, err := tasks.Current(ctx, t.ID)
		if err != nil {
			return out, err
		}
		if cur.ProjectArchived || workflow.IsClosed(cur.Category) {
			if err := u.SetNextSprint(ctx, t.ID, false, !cur.ProjectArchived); err != nil {
				return out, err
			}
			if !cur.ProjectArchived {
				msg := Ev("ev.chg", Fld("Sprint"), i18n.Key("ev.v.next_sprint"), i18n.Key("ev.v.backlog"), Paren(nil))
				if err := u.Emit(ctx, &EntryAppended{Task: t.ID, Author: author, Event: msg}); err != nil {
					return out, err
				}
			}
			continue
		}
		var warned []string
		err = Apply(ctx, tasks, t.ID, Patch{Sprint: &ref, AckWarnings: true, Author: author}, &warned)
		list := &out.Tasks
		switch {
		case errors.Is(err, i18n.ErrInvalid) || errors.Is(err, i18n.ErrConflict):
			list = &out.Skipped
		case err != nil:
			return out, err
		}
		if visible[t.ID] {
			*list = append(*list, t)
			out.Into = into.Name
		}
	}
	return out, nil
}

// CreateSprint заводит запланированный спринт и отдаёт ему отмеченные «следующий»; id перечитывает вызывающий.
func CreateSprint(ctx context.Context, r SprintUnits, in SprintInput) (id int64, adopted Adopted, err error) {
	err = r.Write(ctx, func(u SprintUnit) error {
		if id, err = insertSprint(ctx, u, in, in.Author); err != nil {
			return err
		}
		adopted, err = adoptMarked(ctx, u, u.Author(in.Author))
		return err
	})
	return id, adopted, err
}

// writableSprint — спринт есть и не закрыт.
func writableSprint(ctx context.Context, tx SprintRepo, id int64) (*Sprint, error) {
	sp, err := LoadSprint(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return sp, CheckSprintWritable(sp)
}

// UpdateSprint правит имя, цель, даты и ёмкость запланированного или идущего спринта.
func UpdateSprint(ctx context.Context, r SprintUnits, id int64, in SprintInput) error {
	return r.Write(ctx, func(u SprintUnit) error {
		tx := u.SprintTx()
		sp, err := writableSprint(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := checkSprintSeen(sp, in.IfSeen); err != nil {
			return err
		}
		old := sp.Name
		if err := CheckRunningEdit(sp, in); err != nil {
			return err
		}
		ch, err := SprintChanges(sp, in)
		if err != nil {
			return err
		}
		if in.Name != nil {
			n, err := CheckSprintName(*in.Name)
			if err != nil {
				return err
			}
			if n != sp.Name {
				taken, err := tx.SprintNameTaken(ctx, n, id)
				if err != nil {
					return err
				}
				if taken {
					return i18n.Conflict("err.conflict.sprint_exists", n)
				}
				ch = append(ch, Ev("ev.name_change", sp.Name, n))
				sp.Name = n
			}
		}
		if len(ch) == 0 {
			return nil
		}
		if err := tx.SaveSprint(ctx, id, sp); err != nil {
			return err
		}
		return u.Audit(ctx, in.Author, SprintSubject(id), Ev("au.sprint_changed", old, Join(ch...)))
	})
}

// StartSprint запускает запланированный спринт: один идущий на всю доску, даты подставляются, обещание — SP состава.
func StartSprint(ctx context.Context, r SprintUnits, id int64, in SprintInput) error {
	return r.Write(ctx, func(u SprintUnit) error {
		tx := u.SprintTx()
		author := u.Author(in.Author)
		sp, err := writableSprint(ctx, tx, id)
		if err != nil {
			return err
		}
		if sp.State != "planned" {
			return i18n.Invalid("err.sprint.already_running", sp.Name)
		}
		if err := checkSprintSeen(sp, in.IfSeen); err != nil {
			return err
		}
		running, found, err := tx.ActiveSprint(ctx)
		if err != nil {
			return err
		}
		if found && running.Demo {
			return i18n.Conflict("err.conflict.demo_sprint_running", running.Name)
		}
		if found {
			return i18n.Conflict("err.conflict.sprint_running", running.Name)
		}
		in.Name = nil
		if _, err := SprintChanges(sp, in); err != nil {
			return err
		}
		if err := StartDates(sp, u.Today()); err != nil {
			return err
		}
		if err := tx.Activate(ctx, id, sp); err != nil {
			return err
		}
		var capNote, unest any = "", ""
		if sp.Capacity != nil {
			capNote = Ev("au.sp_cap_note", *sp.Capacity)
		}
		if sp.Unestimated > 0 {
			unest = Ev("au.sp_unest_note", sp.Unestimated)
		}
		return u.Audit(ctx, author, SprintSubject(id), Ev("au.sprint_started", sp.Name, sp.StartDate, sp.EndDate, sp.Points, capNote, unest))
	})
}

// tailTarget выбирает спринт для незакрытых задач по move_to; nil — в бэклог, а с res.NextSprint — в бэклог
// с отметкой «следующий спринт».
func tailTarget(ctx context.Context, u SprintUnit, sp *Sprint, open []Ref, in CompleteInput, author string, res *CompleteResult) (*Sprint, error) {
	tx := u.SprintTx()
	switch ParseTailChoice(in.MoveTo) {
	case TailAsk:
		next, _, _ := tx.NextPlanned(ctx, sp.ID)
		return nil, AskTail(sp, open, next)
	case TailBacklog:
		return nil, nil
	case TailNext:
		target, found, err := tx.NextPlanned(ctx, sp.ID)
		if err != nil {
			return nil, err
		}
		if !found {
			// За спринтом демо свой спринт не встаёт, а отметка ушла бы именно в него.
			if sp.Demo {
				return nil, i18n.Invalid("err.sprint.no_planned")
			}
			res.NextSprint = true
			return nil, nil
		}
		return target, nil
	case TailNew:
		if in.NewSprint != nil && in.NewSprint.Name != nil && strings.TrimSpace(*in.NewSprint.Name) != "" {
			nid, err := insertSprint(ctx, u, *in.NewSprint, author)
			if err != nil {
				return nil, err
			}
			if res.Adopted, err = adoptMarked(ctx, u, author); err != nil {
				return nil, err
			}
			return LoadSprint(ctx, tx, nid)
		}
		name, err := ContinuedName(sp.Name, func(n string) (bool, error) { return tx.SprintNameTaken(ctx, n, 0) })
		if err != nil {
			return nil, err
		}
		if _, err := CheckSprintName(name); err != nil {
			return nil, err
		}
		nid, err := tx.InsertSprint(ctx, name, Sprint{Goal: sp.Goal, Capacity: sp.Capacity})
		if err != nil {
			return nil, err
		}
		if res.Adopted, err = adoptMarked(ctx, u, author); err != nil {
			return nil, err
		}
		target, err := LoadSprint(ctx, tx, nid)
		if err != nil {
			return nil, err
		}
		return target, u.Audit(ctx, author, SprintSubject(nid), Ev("au.sprint_tail_created", name, sp.Name))
	}
	tid, _, err := u.ResolveSprint(ctx, strings.TrimSpace(in.MoveTo))
	if err != nil {
		return nil, err
	}
	if tid == nil || *tid == sp.ID {
		return nil, i18n.Invalid("err.sprint.unfinished_stay")
	}
	target, err := LoadSprint(ctx, tx, *tid)
	if err != nil {
		return nil, err
	}
	return target, CheckTailTarget(target)
}

// leaveToBacklog дописывает к событию смену статуса по правилу «спринт ⇔ статус», где процесс пускает
// (To Do → Backlog); начатая работа статус сохраняет: завершение и удаление спринта из-за неё не отказывают.
func leaveToBacklog(ctx context.Context, u SprintUnit, t Ref, msg i18n.M) (i18n.M, error) {
	project, err := u.ProjectOf(ctx, t.ID)
	if err != nil {
		return msg, err
	}
	wf, err := WorkflowOf(ctx, u.Workflows(), project)
	if err != nil {
		return msg, err
	}
	st, err := SprintMoveStatus(wf, Placed{Status: t.Status, StatusLabel: t.StatusLabel, Category: t.Category, Handle: t.Handle()}, nil)
	if err != nil || st == "" {
		return msg, nil
	}
	if err := u.SetStatus(ctx, t.ID, st); err != nil {
		return msg, err
	}
	return Join(msg, Ev("ev.chg", Fld("State"), St{WF: wf.ID, Key: t.Status, Lab: t.StatusLabel}, StOf(wf, wf.Status(st)), Paren(nil))), nil
}

// CompleteSprint завершает идущий спринт: замораживает состав, переносит незакрытое по выбору, пишет итоги.
// Sprint в ответе заполняет вызывающий: числа зависят от принципала.
func CompleteSprint(ctx context.Context, r SprintUnits, id int64, in CompleteInput) (*CompleteResult, error) {
	res := &CompleteResult{Moved: []Ref{}}
	err := r.Write(ctx, func(u SprintUnit) error {
		tx := u.SprintTx()
		author := u.Author(in.Author)
		sp, err := writableSprint(ctx, tx, id)
		if err != nil {
			return err
		}
		if sp.State != "active" {
			return i18n.Invalid("err.sprint.not_running", sp.Name)
		}
		open, err := tx.SprintTasks(ctx, id, true)
		if err != nil {
			return err
		}
		// Последняя точка burndown — до закрытия, пока спринт активен.
		if err := tx.SnapBurndown(ctx); err != nil {
			return err
		}
		var target *Sprint
		if len(open) > 0 {
			if target, err = tailTarget(ctx, u, sp, open, in, author, res); err != nil {
				return err
			}
		}
		// Состав замораживается целиком, до переноса хвоста.
		if err := tx.Freeze(ctx, id); err != nil {
			return err
		}
		for _, t := range open {
			var to *int64
			var toName any = i18n.Key("ev.v.backlog")
			if target != nil {
				to, toName = &target.ID, target.Name
			}
			if res.NextSprint {
				toName = i18n.Key("ev.v.next_sprint")
			}
			if err := u.MoveTask(ctx, t.ID, to); err != nil {
				return err
			}
			if res.NextSprint {
				if err := u.SetNextSprint(ctx, t.ID, true, true); err != nil {
					return err
				}
			}
			msg := Ev("ev.chg", Fld("Sprint"), sp.Name, toName, Paren{Ev("ev.why_sprint_done", sp.Name)})
			if to == nil {
				if msg, err = leaveToBacklog(ctx, u, t, msg); err != nil {
					return err
				}
			}
			if err := u.Emit(ctx, &EntryAppended{Task: t.ID, Author: author, Event: msg}); err != nil {
				return err
			}
		}
		res.Moved = open
		if target != nil {
			res.MovedTo = target.Name
		}
		if err := tx.Close(ctx, id, sp.Points); err != nil {
			return err
		}
		committed := 0
		if sp.Committed != nil {
			committed = *sp.Committed
		}
		var tail any = ""
		if len(open) > 0 {
			var dest any = i18n.Key("au.sp_to_backlog")
			if res.NextSprint {
				dest = i18n.Key("au.sp_to_next")
			}
			if target != nil {
				dest = Ev("au.sp_to", target.Name)
			}
			tail = Ev("au.sp_tail", len(open), dest)
		}
		return u.Audit(ctx, author, SprintSubject(id), Ev("au.sprint_done", sp.Name, sp.DonePoints, sp.Points, committed, tail))
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// DeleteSprint удаляет запланированный спринт; его задачи уходят в бэклог — с подтверждением числа
// и событием на каждой. Идущий и закрытый не удаляют.
func DeleteSprint(ctx context.Context, r SprintUnits, id int64, confirm int, author string) error {
	return r.Write(ctx, func(u SprintUnit) error {
		tx := u.SprintTx()
		author := u.Author(author)
		sp, err := writableSprint(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := CheckDeletable(sp); err != nil {
			return err
		}
		tasks, err := tx.SprintTasks(ctx, id, false)
		if err != nil {
			return err
		}
		if err := AskDeleteConfirm(sp, tasks, confirm); err != nil {
			return err
		}
		for _, t := range tasks {
			msg := Ev("ev.chg", Fld("Sprint"), sp.Name, i18n.Key("ev.v.backlog"), Paren{i18n.Key("ev.why_sprint_deleted")})
			if msg, err = leaveToBacklog(ctx, u, t, msg); err != nil {
				return err
			}
			if err := u.Emit(ctx, &EntryAppended{Task: t.ID, Author: author, Event: msg, Touch: true}); err != nil {
				return err
			}
		}
		if err := u.DetachAll(ctx, id); err != nil {
			return err
		}
		if err := tx.Remove(ctx, id); err != nil {
			return err
		}
		return u.Audit(ctx, author, SprintSubject(id), Ev("au.sprint_deleted", sp.Name, len(tasks)))
	})
}
