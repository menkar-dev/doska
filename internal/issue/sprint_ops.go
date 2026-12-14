package issue

import (
	"context"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Сценарии спринта: создание, правка, старт, завершение, удаление. Решения — здесь, хранилище
// за SprintTx только читает и пишет строки; события журнала задач идут через Sink, журнал настроек — через Audit.

// SprintRepo — порт сценариев спринта. Права: спринтами распоряжается только администратор.
type SprintRepo interface {
	RequireAdmin(ctx context.Context) error
	Write(ctx context.Context, fn func(SprintTx) error) error
}

// SprintTx — чтения и записи сценариев спринта внутри единицы работы; решений в них нет.
type SprintTx interface {
	// Sink — события журнала задач, перенесённых из спринта.
	Sink
	SprintNames
	Author(a string) string
	Today() string
	WorkflowReader
	ResolveSprint(ctx context.Context, ref string) (*int64, error)
	ProjectOf(ctx context.Context, task int64) (string, error)

	// Sprint — спринт с числами по составу; нет такого — NotFound.
	Sprint(ctx context.Context, id int64) (*Sprint, error)
	// ActiveSprintName — имя идущего спринта; found == false, если идущего нет.
	ActiveSprintName(ctx context.Context) (name string, found bool, err error)
	// NextPlanned — ближайший запланированный спринт, кроме except; nil — его нет.
	NextPlanned(ctx context.Context, except int64) (*Sprint, error)
	// SprintTasks — задачи спринта по номеру; openOnly — только незакрытые.
	SprintTasks(ctx context.Context, id int64, openOnly bool) ([]Ref, error)

	InsertSprint(ctx context.Context, name string, sp Sprint) (int64, error)
	SaveSprint(ctx context.Context, id int64, sp *Sprint) error
	// Activate запускает спринт: даты, цель, ёмкость и обещанные SP берутся из sp.
	Activate(ctx context.Context, id int64, sp *Sprint) error
	// Freeze замораживает состав спринта (задача, SP и категория на этот момент).
	Freeze(ctx context.Context, id int64) error
	MoveTask(ctx context.Context, task int64, to *int64) error
	SetStatus(ctx context.Context, task int64, status string) error
	DetachAll(ctx context.Context, sprint int64) error
	Close(ctx context.Context, id int64, scope int) error
	Remove(ctx context.Context, id int64) error
	// SnapBurndown снимает точку burndown активных спринтов, пока спринт ещё идёт.
	SnapBurndown(ctx context.Context) error
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

// SprintSubject — адресат записи журнала настроек о спринте.
func SprintSubject(id int64) string { return "sprint:" + strconv.FormatInt(id, 10) }

func insertSprint(ctx context.Context, tx SprintTx, in SprintInput, author string) (int64, error) {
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
	return id, tx.Audit(ctx, author, SprintSubject(id), Ev("au.sprint_created", name))
}

// CreateSprint заводит запланированный спринт; id перечитывает вызывающий.
func CreateSprint(ctx context.Context, r SprintRepo, in SprintInput) (id int64, err error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return 0, err
	}
	err = r.Write(ctx, func(tx SprintTx) error {
		id, err = insertSprint(ctx, tx, in, in.Author)
		return err
	})
	return id, err
}

// writableSprint — спринт есть и не закрыт.
func writableSprint(ctx context.Context, tx SprintTx, id int64) (*Sprint, error) {
	sp, err := tx.Sprint(ctx, id)
	if err != nil {
		return nil, err
	}
	return sp, CheckSprintWritable(sp)
}

// UpdateSprint правит имя, цель, даты и ёмкость запланированного или идущего спринта.
func UpdateSprint(ctx context.Context, r SprintRepo, id int64, in SprintInput) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx SprintTx) error {
		sp, err := writableSprint(ctx, tx, id)
		if err != nil {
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
		return tx.Audit(ctx, in.Author, SprintSubject(id), Ev("au.sprint_changed", old, Join(ch...)))
	})
}

// StartSprint запускает запланированный спринт: один идущий на всю доску, даты подставляются, обещание — SP состава.
func StartSprint(ctx context.Context, r SprintRepo, id int64, in SprintInput) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx SprintTx) error {
		author := tx.Author(in.Author)
		sp, err := writableSprint(ctx, tx, id)
		if err != nil {
			return err
		}
		if sp.State != "planned" {
			return i18n.Invalid("err.sprint.already_running", sp.Name)
		}
		other, found, err := tx.ActiveSprintName(ctx)
		if err != nil {
			return err
		}
		if found {
			return i18n.Conflict("err.conflict.sprint_running", other)
		}
		in.Name = nil
		if _, err := SprintChanges(sp, in); err != nil {
			return err
		}
		if err := StartDates(sp, tx.Today()); err != nil {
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
		return tx.Audit(ctx, author, SprintSubject(id), Ev("au.sprint_started", sp.Name, sp.StartDate, sp.EndDate, sp.Points, capNote, unest))
	})
}

// tailTarget выбирает спринт для незакрытых задач по move_to; nil — в бэклог.
func tailTarget(ctx context.Context, tx SprintTx, sp *Sprint, open []Ref, in CompleteInput, author string) (*Sprint, error) {
	switch ParseTailChoice(in.MoveTo) {
	case TailAsk:
		next, _ := tx.NextPlanned(ctx, sp.ID)
		return nil, AskTail(sp, open, next)
	case TailBacklog:
		return nil, nil
	case TailNext:
		target, err := tx.NextPlanned(ctx, sp.ID)
		if err != nil {
			return nil, err
		}
		if target == nil {
			return nil, i18n.Invalid("err.sprint.no_planned")
		}
		return target, nil
	case TailNew:
		if in.NewSprint != nil && in.NewSprint.Name != nil && strings.TrimSpace(*in.NewSprint.Name) != "" {
			nid, err := insertSprint(ctx, tx, *in.NewSprint, author)
			if err != nil {
				return nil, err
			}
			return tx.Sprint(ctx, nid)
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
		target, err := tx.Sprint(ctx, nid)
		if err != nil {
			return nil, err
		}
		return target, tx.Audit(ctx, author, SprintSubject(nid), Ev("au.sprint_tail_created", name, sp.Name))
	}
	tid, err := tx.ResolveSprint(ctx, strings.TrimSpace(in.MoveTo))
	if err != nil {
		return nil, err
	}
	if tid == nil || *tid == sp.ID {
		return nil, i18n.Invalid("err.sprint.unfinished_stay")
	}
	target, err := tx.Sprint(ctx, *tid)
	if err != nil {
		return nil, err
	}
	return target, CheckTailTarget(target)
}

// leaveToBacklog дописывает к событию смену статуса по правилу «спринт ⇔ статус», где процесс пускает
// (To Do → Backlog); начатая работа статус сохраняет: завершение и удаление спринта из-за неё не отказывают.
func leaveToBacklog(ctx context.Context, tx SprintTx, t Ref, msg i18n.M) (i18n.M, error) {
	project, err := tx.ProjectOf(ctx, t.ID)
	if err != nil {
		return msg, err
	}
	wf, err := WorkflowOf(ctx, tx, project)
	if err != nil {
		return msg, err
	}
	st, err := SprintMoveStatus(wf, Placed{Status: t.Status, StatusLabel: t.StatusLabel, Category: t.Category, Handle: t.Handle()}, nil)
	if err != nil || st == "" {
		return msg, nil
	}
	if err := tx.SetStatus(ctx, t.ID, st); err != nil {
		return msg, err
	}
	return Join(msg, Ev("ev.chg", Fld("State"), St{WF: wf.ID, Key: t.Status, Lab: t.StatusLabel}, StOf(wf, wf.Status(st)), Paren(nil))), nil
}

// CompleteSprint завершает идущий спринт: замораживает состав, переносит незакрытое по выбору, пишет итоги.
// Sprint в ответе заполняет вызывающий: числа зависят от принципала.
func CompleteSprint(ctx context.Context, r SprintRepo, id int64, in CompleteInput) (*CompleteResult, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	res := &CompleteResult{Moved: []Ref{}}
	err := r.Write(ctx, func(tx SprintTx) error {
		author := tx.Author(in.Author)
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
			if target, err = tailTarget(ctx, tx, sp, open, in, author); err != nil {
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
			if err := tx.MoveTask(ctx, t.ID, to); err != nil {
				return err
			}
			msg := Ev("ev.chg", Fld("Sprint"), sp.Name, toName, Paren{Ev("ev.why_sprint_done", sp.Name)})
			if to == nil {
				if msg, err = leaveToBacklog(ctx, tx, t, msg); err != nil {
					return err
				}
			}
			if err := tx.Emit(ctx, &EntryAppended{Task: t.ID, Author: author, Event: msg}); err != nil {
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
			if target != nil {
				dest = Ev("au.sp_to", target.Name)
			}
			tail = Ev("au.sp_tail", len(open), dest)
		}
		return tx.Audit(ctx, author, SprintSubject(id), Ev("au.sprint_done", sp.Name, sp.DonePoints, sp.Points, committed, tail))
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// DeleteSprint удаляет запланированный спринт; его задачи уходят в бэклог — с подтверждением числа
// и событием на каждой. Идущий и закрытый не удаляют.
func DeleteSprint(ctx context.Context, r SprintRepo, id int64, confirm int, author string) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx SprintTx) error {
		author := tx.Author(author)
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
			if msg, err = leaveToBacklog(ctx, tx, t, msg); err != nil {
				return err
			}
			if err := tx.Emit(ctx, &EntryAppended{Task: t.ID, Author: author, Event: msg, Touch: true}); err != nil {
				return err
			}
		}
		if err := tx.DetachAll(ctx, id); err != nil {
			return err
		}
		if err := tx.Remove(ctx, id); err != nil {
			return err
		}
		return tx.Audit(ctx, author, SprintSubject(id), Ev("au.sprint_deleted", sp.Name, len(tasks)))
	})
}
