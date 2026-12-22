package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// MoveInBacklog ставит задачу бэклога перед before или после after (ровно одно из двух), тоже из бэклога.
// Если ключ от этого стал длиннее RankMaxLen, ранги всей доски пересчитываются той же единицей работы.
func MoveInBacklog(ctx context.Context, r Repo, id, before, after int64, author string) error {
	if err := r.CheckIDs(ctx, []string{PermEdit}, id, before, after); err != nil {
		return err
	}
	if (before == 0) == (after == 0) {
		return i18n.Invalid("err.rank.before_after")
	}
	target := before + after
	if target == id {
		return i18n.Invalid("err.rank.self")
	}
	return r.Write(ctx, func(tx Tx) error {
		var tr string
		for _, x := range []int64{id, target} {
			t, err := tx.Current(ctx, x)
			if err != nil {
				return err
			}
			if t.Category != "backlog" {
				return i18n.Invalid("err.rank.not_backlog", tx.TaskLabel(ctx, x), t.StatusLabel)
			}
			if x == id && t.ProjectArchived {
				return i18n.Invalid("err.rank.archived", t.Project, tx.TaskLabel(ctx, x))
			}
			tr = t.Rank
		}
		var rank string
		var msg i18n.M
		if before != 0 {
			nb, err := tx.NeighborRank(ctx, tr, id, true)
			if err != nil {
				return err
			}
			rank = RankBetween(nb, tr)
			msg = Ev("ev.backlog_before", tx.TaskLabel(ctx, target))
		} else {
			nb, err := tx.NeighborRank(ctx, tr, id, false)
			if err != nil {
				return err
			}
			rank = RankBetween(tr, nb)
			msg = Ev("ev.backlog_after", tx.TaskLabel(ctx, target))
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
	})
}
