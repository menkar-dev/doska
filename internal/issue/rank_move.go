package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Ровно одно из before и after. Кроме бэклога порядок есть у карточек одной колонки простого проекта.
// then встают следом за id, по порядку, в той же транзакции.
func MoveInBacklog(ctx context.Context, r Repo, id, before, after int64, then []int64, author string) error {
	ctx = Guarded(ctx)
	if err := r.CheckIDs(ctx, []string{PermPlan}, append([]int64{id, before, after}, then...)...); err != nil {
		return err
	}
	if len(then) >= BulkMax {
		return i18n.Invalid("err.bulk.too_many", len(then)+1, BulkMax)
	}
	if (before == 0) == (after == 0) {
		return i18n.Invalid("err.rank.before_after")
	}
	return r.Write(ctx, func(tx Tx) error {
		if err := moveNextTo(ctx, tx, id, before, after, author); err != nil {
			return err
		}
		prev := id
		for _, x := range then {
			if err := moveNextTo(ctx, tx, x, 0, prev, author); err != nil {
				return err
			}
			prev = x
		}
		return nil
	})
}

func moveNextTo(ctx context.Context, tx Tx, id, before, after int64, author string) error {
	target := before + after
	if target == id {
		return i18n.Invalid("err.rank.self")
	}
	cur, err := tx.Current(ctx, id)
	if err != nil {
		return err
	}
	other, err := tx.Current(ctx, target)
	if err != nil {
		return err
	}
	if cur.ProjectArchived {
		return i18n.Invalid("err.rank.archived", cur.Project, tx.TaskLabel(ctx, id))
	}
	column := false
	if cur.Category != "backlog" || other.Category != "backlog" {
		simple := false
		if cur.Project != "" && other.Project == cur.Project {
			w, err := WorkflowOf(ctx, tx, cur.Project)
			if err != nil {
				return err
			}
			simple = w.Project != ""
		}
		if !simple {
			x, at := cur, id
			if cur.Category == "backlog" {
				x, at = other, target
			}
			return i18n.Invalid("err.rank.not_backlog", tx.TaskLabel(ctx, at), x.StatusLabel)
		}
		if other.Status != cur.Status {
			return i18n.Invalid("err.rank.other_column", tx.TaskLabel(ctx, target), tx.TaskLabel(ctx, id))
		}
		column = true
	}
	tr := other.Rank
	var rank string
	var msg i18n.M
	if before != 0 {
		nb, err := tx.NeighborRank(ctx, tr, id, true)
		if err != nil {
			return err
		}
		rank = RankBetween(nb, tr)
		msg = Ev(orderEvent(column, "ev.column_before", "ev.backlog_before"), tx.TaskLabel(ctx, target))
	} else {
		nb, err := tx.NeighborRank(ctx, tr, id, false)
		if err != nil {
			return err
		}
		rank = RankBetween(tr, nb)
		msg = Ev(orderEvent(column, "ev.column_after", "ev.backlog_after"), tx.TaskLabel(ctx, target))
	}
	if err := tx.SetRank(ctx, id, rank); err != nil {
		return err
	}
	if err := tx.Emit(ctx, &EntryAppended{Task: id, Author: tx.Author(author), Event: msg}); err != nil {
		return err
	}
	if RankOverflow(rank) {
		return tx.Rebalance(ctx)
	}
	return nil
}

func orderEvent(column bool, inColumn, inBacklog string) string {
	if column {
		return inColumn
	}
	return inBacklog
}
