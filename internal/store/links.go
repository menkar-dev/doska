package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Связи хранятся один раз, в каноническом виде (kind, src, dst): blocks, parent,
// relates_to (src < dst), duplicates. Обратные имена (blocked_by, subtask_of,
// duplicated_by) canonLink приводит к хранимому.

// LinkTypes — что принимают REST и MCP, с подписями для интерфейса.
var LinkTypes = []struct{ Type, Label string }{
	{linkBlocks, "blocks"},
	{"blocked_by", "is blocked by"},
	{"relates_to", "relates to"},
	{"parent_of", "is the parent of (epic → issue)"},
	{"subtask_of", "is a subtask of"},
	{"duplicates", "duplicates"},
	{"duplicated_by", "is duplicated by"},
}

func canonLink(from int64, typ string, to int64) (kind string, src, dst int64, err error) {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "blocks":
		return linkBlocks, from, to, nil
	case "blocked_by":
		return linkBlocks, to, from, nil
	case "relates_to", "relates", "related":
		if from > to {
			from, to = to, from
		}
		return "relates_to", from, to, nil
	case "parent_of", "parent":
		return "parent", from, to, nil
	case "subtask_of", "subtask", "child_of":
		return "parent", to, from, nil
	case "duplicates":
		return "duplicates", from, to, nil
	case "duplicated_by":
		return "duplicates", to, from, nil
	}
	return "", 0, 0, i18n.Invalid("err.link.type", typ)
}

// Подписи события на каждой из сторон.
func linkPhrases(q Querier, kind string, src, dst int64) (onSrc, onDst i18n.M) {
	ls, ld := taskLabel(q, src), taskLabel(q, dst)
	switch kind {
	case linkBlocks:
		return ev("ev.lk.blocks", ld), ev("ev.lk.blocked_by", ls)
	case "parent":
		return ev("ev.lk.subtask", ld), ev("ev.lk.subtask_of", ls)
	case "duplicates":
		return ev("ev.lk.duplicates", ld), ev("ev.lk.duplicated_by", ls)
	default:
		return ev("ev.lk.relates", ld), ev("ev.lk.relates", ls)
	}
}

// reaches отвечает, достижима ли цель из start по рёбрам kind в направлении src→dst.
func reaches(tx *sql.Tx, kind string, start, goal int64) (bool, error) {
	seen := map[int64]bool{start: true}
	queue := []int64{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == goal {
			return true, nil
		}
		rows, err := tx.Query(`SELECT dst FROM task_links WHERE kind = ? AND src = ?`, kind, cur)
		if err != nil {
			return false, err
		}
		for rows.Next() {
			var d int64
			if err := rows.Scan(&d); err != nil {
				rows.Close()
				return false, err
			}
			if !seen[d] {
				seen[d] = true
				queue = append(queue, d)
			}
		}
		rows.Close()
	}
	return false, nil
}

// Link создаёт связь. Повтор существующей — не ошибка и не событие.
// Отказывает: связь с собой, цикл в blocks или parent, второй родитель,
// взаимные дубликаты.
func (s *Store) Link(ctx context.Context, from int64, typ string, to int64, author string) error {
	_, err := s.LinkAdded(ctx, from, typ, to, author)
	return err
}

// LinkAdded — Link, который говорит, была ли связь вставлена (false — такая уже стояла).
func (s *Store) LinkAdded(ctx context.Context, from int64, typ string, to int64, author string) (added bool, err error) {
	if err := s.writeIDs(ctx, from, to); err != nil {
		return false, err
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		added = false
		if kind, src, dst, err := canonLink(from, typ, to); err == nil {
			var dup int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM task_links WHERE kind = ? AND src = ? AND dst = ?`, kind, src, dst).Scan(&dup); err != nil {
				return err
			}
			added = dup == 0
		}
		return s.linkTx(tx, from, typ, to, authorOr(author))
	})
	return added && err == nil, err
}

func (s *Store) linkTx(tx *sql.Tx, from int64, typ string, to int64, author string) error {
	kind, src, dst, err := canonLink(from, typ, to)
	if err != nil {
		return err
	}
	if src == dst {
		return i18n.Invalid("err.link.self")
	}
	for _, id := range []int64{src, dst} {
		if err := linkable(tx, id); err != nil {
			return err
		}
	}
	var dup int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM task_links WHERE kind = ? AND src = ? AND dst = ?`, kind, src, dst).Scan(&dup); err != nil {
		return err
	}
	if dup > 0 {
		return nil
	}
	switch kind {
	case linkBlocks, "parent":
		// Ребро src→dst замыкает цикл, если dst уже ведёт к src.
		cyc, err := reaches(tx, kind, dst, src)
		if err != nil {
			return err
		}
		if cyc {
			if kind == linkBlocks {
				return i18n.Invalid("err.link.cycle_block", taskLabel(tx, dst), taskLabel(tx, src))
			}
			return i18n.Invalid("err.link.cycle_hierarchy", taskLabel(tx, dst), taskLabel(tx, src))
		}
	case "duplicates":
		// «A дублирует B» и «B дублирует A» вместе не значат ничего: какая из
		// двух остаётся, было бы не сказать.
		var back int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM task_links WHERE kind = 'duplicates' AND src = ? AND dst = ?`, dst, src).Scan(&back); err != nil {
			return err
		}
		if back > 0 {
			return i18n.Invalid("err.link.mutual_dup", taskLabel(tx, dst), taskLabel(tx, src))
		}
	}
	if kind == "parent" {
		var p int64
		err := tx.QueryRow(`SELECT src FROM task_links WHERE kind = 'parent' AND dst = ?`, dst).Scan(&p)
		if err == nil {
			return i18n.Invalid("err.link.has_parent", taskLabel(tx, dst), taskLabel(tx, p))
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO task_links(kind, src, dst, created_at) VALUES (?,?,?,?)`, kind, src, dst, s.Stamp()); err != nil {
		return err
	}
	if kind == "parent" {
		// Правила типов: эпик без родителя, у подзадачи нет детей и родитель-не-эпик.
		for _, id := range []int64{dst, src} {
			if err := typeConflict(tx, id); err != nil {
				return err
			}
		}
	}
	onSrc, onDst := linkPhrases(tx, kind, src, dst)
	if err := s.touchLog(tx, src, author, ev("ev.link_added", onSrc)); err != nil {
		return err
	}
	return s.touchLog(tx, dst, author, ev("ev.link_added", onDst))
}

// Unlink снимает связь. Если сняли последний открытый блокер открытой
// задачи — пишем ей об этом так же, как при закрытии блокера.
func (s *Store) Unlink(ctx context.Context, from int64, typ string, to int64, author string) error {
	if err := s.writeIDs(ctx, from, to); err != nil {
		return err
	}
	kind, src, dst, err := canonLink(from, typ, to)
	if err != nil {
		return err
	}
	author = authorOr(author)
	return s.write(ctx, func(tx *sql.Tx) error {
		for _, id := range []int64{src, dst} {
			if err := linkable(tx, id); err != nil && !errors.Is(err, i18n.ErrNotFound) {
				return err
			}
		}
		res, err := tx.Exec(`DELETE FROM task_links WHERE kind = ? AND src = ? AND dst = ?`, kind, src, dst)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return i18n.NotFound("err.nf.link")
		}
		onSrc, onDst := linkPhrases(tx, kind, src, dst)
		if err := s.touchLog(tx, src, author, ev("ev.link_removed", onSrc)); err != nil {
			return err
		}
		if err := s.touchLog(tx, dst, author, ev("ev.link_removed", onDst)); err != nil {
			return err
		}
		if kind == linkBlocks {
			var srcSt, dstSt string
			if err := tx.QueryRow(`SELECT category FROM task_state WHERE task_id = ?`, src).Scan(&srcSt); err != nil {
				return err
			}
			if err := tx.QueryRow(`SELECT category FROM task_state WHERE task_id = ?`, dst).Scan(&dstSt); err != nil {
				return err
			}
			open, err := openBlockersTx(tx, dst)
			if err != nil {
				return err
			}
			if !workflow.IsClosed(srcSt) && !workflow.IsClosed(dstSt) && len(open) == 0 {
				if err := s.logTx(tx, dst, author, ev("ev.no_blockers")); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// linkable — задача есть и её проект не в архиве: связь пишет события на
// обе стороны, а задачи архивного проекта только для чтения.
func linkable(tx *sql.Tx, id int64) error {
	t, err := getTx(tx, id)
	if err != nil {
		return err
	}
	if t.ProjectArchived {
		return i18n.Invalid("err.link.archived", t.Project, taskLabel(tx, id))
	}
	return nil
}

func (s *Store) touchLog(tx *sql.Tx, id int64, author string, e i18n.M) error {
	if _, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, s.Stamp(), id); err != nil {
		return err
	}
	return s.logTx(tx, id, author, e)
}
