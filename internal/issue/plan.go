package issue

import (
	"context"
	"sort"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
)

// SprintLoad — объём спринта: SP и число задач.
type SprintLoad struct {
	Points int `json:"points"`
	Tasks  int `json:"tasks"`
}

// PlanRepo — порт планирования: пакет правок спринта плюс чтения вне единицы работы.
type PlanRepo interface {
	Repo
	// SprintFor — спринт с числами, видимыми принципалу запроса.
	SprintFor(ctx context.Context, id int64) (*Sprint, error)
	// TaskRef — номер задачи по номеру или ключу из запроса.
	TaskRef(ctx context.Context, ref string) (int64, error)
	// Velocity — среднее «сделано» трёх последних закрытых спринтов.
	Velocity(ctx context.Context) (float64, error)
}

// PlanRun — прогон планирования: спринт до правки, номера задач пакета и итог пакета.
type PlanRun struct {
	Sprint *Sprint
	IDs    []int64
	Out    *BatchOut
}

// Plan — добавить и вынуть задачи спринта одним пакетом: всё или ничего. Правка каждой задачи — та же,
// что у одиночной (правило «спринт ⇔ статус» не копируется). Пробный прогон откатывается.
func Plan(ctx context.Context, r PlanRepo, sprintID int64, in PlanInput) (*PlanRun, error) {
	if err := r.CheckIDs(ctx, append(append([]int64{}, in.Add...), in.Remove...)...); err != nil {
		return nil, err
	}
	before, err := r.SprintFor(ctx, sprintID)
	if err != nil {
		return nil, err
	}
	if before.State == "closed" {
		return nil, i18n.Invalid("err.sprint.frozen", before.Name)
	}
	if len(in.Add)+len(in.Remove) == 0 {
		return nil, i18n.Invalid("err.sprint.nothing_to_do")
	}
	isRemove := map[int64]bool{}
	for _, id := range in.Remove {
		isRemove[id] = true
	}
	for _, id := range in.Add {
		if isRemove[id] {
			return nil, i18n.Invalid("err.sprint.both_add_remove", id)
		}
	}
	ids := append(append([]int64{}, in.Add...), in.Remove...)
	ref := strconv.FormatInt(sprintID, 10)
	// if_updated_at: ключ — номер или ключ задачи (как в add/remove), только из
	// этого пакета; иначе проверка молча не сработала бы.
	ifUpdated := map[string]string{}
	inBatch := map[int64]bool{}
	for _, id := range ids {
		inBatch[id] = true
	}
	if in.Undo {
		for _, id := range in.Remove {
			covered := false
			for k := range in.IfUpdatedAt {
				if rid, err := r.TaskRef(ctx, k); err == nil && rid == id {
					covered = true
				}
			}
			if !covered {
				return nil, i18n.Invalid("err.sprint.undo_need", id)
			}
		}
	}
	// Порядок ключей фиксирован: от него зависит, какой попадёт в текст ошибки.
	keys := make([]string, 0, len(in.IfUpdatedAt))
	for k := range in.IfUpdatedAt {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := in.IfUpdatedAt[k]
		id, err := r.TaskRef(ctx, k)
		if err != nil {
			return nil, i18n.Invalid("err.sprint.if_updated_at", k, i18n.Nested(err))
		}
		if !inBatch[id] {
			return nil, i18n.Invalid("err.sprint.if_updated_at_orphan", k, id)
		}
		ifUpdated[strconv.FormatInt(id, 10)] = v
	}
	// Вынуть можно только то, что в этом спринте: иначе «убрать из спринта»
	// молча выбросило бы задачу из соседнего.
	check := func(tx Tx) ([]BulkFailure, error) {
		var fails []BulkFailure
		for _, id := range in.Remove {
			cur, found, err := tx.SprintOf(ctx, id)
			if err != nil {
				return nil, err
			}
			if !found {
				continue // «нет задачи» назовёт сам пакет
			}
			if cur == nil || *cur != sprintID {
				fails = append(fails, FailureOf(id, i18n.Invalid("err.sprint.task_not_in", before.Name)))
			}
		}
		return fails, nil
	}
	out, err := RunBatch(ctx, r, Batch{IDs: ids, Ack: in.AckWarnings, Dry: in.DryRun, Before: check, Patch: func(cur *State) Patch {
		p := Patch{Author: in.Author, IfUpdatedAt: ifUpdated[strconv.FormatInt(cur.ID, 10)]}
		to := ref
		if isRemove[cur.ID] {
			to = ""
		}
		p.Sprint = &to
		p.LeaveStarted = in.Undo && isRemove[cur.ID]
		return p
	}})
	if err != nil {
		return nil, err
	}
	return &PlanRun{Sprint: before, IDs: ids, Out: out}, nil
}

// Summary — объём спринта после пакета и его velocity; без закрытых спринтов в пакете — среднее по доске.
func (p *PlanRun) Summary(ctx context.Context, r PlanRepo) (SprintLoad, float64, error) {
	after := SprintLoad{Points: p.Sprint.Points, Tasks: p.Sprint.Tasks}
	var velocity float64
	for _, d := range p.Out.Sprints {
		if d.ID == p.Sprint.ID {
			after = SprintLoad{Points: d.After, Tasks: d.TasksAfter}
			velocity = d.Velocity
		}
	}
	var err error
	if velocity == 0 {
		velocity, err = r.Velocity(ctx)
	}
	return after, velocity, err
}
