package issue

import (
	"context"
	"sort"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
)

type SprintLoad struct{ Points, Tasks int }

type PlanRepo interface {
	Repo
	PlanReads
}

type PlanRun struct {
	Sprint *Sprint
	IDs    []int64
	Out    *BatchOut
}

// Всё или ничего; пробный прогон откатывается.
func Plan(ctx context.Context, r PlanRepo, sprints SprintRepo, sprintID int64, in PlanInput) (*PlanRun, error) {
	if err := r.CheckIDs(ctx, []string{PermPlan}, append(append([]int64{}, in.Add...), in.Remove...)...); err != nil {
		return nil, err
	}
	before, err := LoadSprint(ctx, sprints, sprintID)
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
	// Только задачи этого пакета: иначе проверка молча не сработала бы.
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
	// Иначе «убрать из спринта» молча выбросило бы задачу из соседнего.
	check := func(tx Tx) ([]BulkFailure, error) {
		var fails []BulkFailure
		for _, id := range in.Remove {
			cur, found, err := tx.SprintOf(ctx, id)
			if err != nil {
				return nil, err
			}
			if !found {
				continue
			}
			if cur == nil || *cur != sprintID {
				fails = append(fails, FailureOf(id, i18n.Invalid("err.sprint.task_not_in", before.Name)))
			}
		}
		return fails, nil
	}
	out, err := RunBatch(ctx, r, Batch{IDs: ids, Perms: []string{PermPlan}, Ack: in.AckWarnings, Dry: in.DryRun, Before: check, Moves: true, Patch: func(cur *State) Patch {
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

// Без закрытых спринтов в пакете — среднее по доске.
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
