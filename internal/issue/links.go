package issue

import (
	"context"
	"errors"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Связи хранятся один раз, в каноническом виде (kind, src, dst): blocks, parent, relates_to (src < dst),
// duplicates. Обратные имена (blocked_by, subtask_of, duplicated_by) CanonLink приводит к хранимому.

// LinkBlocks — вид связи «src блокирует dst».
const LinkBlocks = "blocks"

// LinkTypes — что принимают REST и MCP, с подписями для интерфейса.
var LinkTypes = []struct{ Type, Label string }{
	{LinkBlocks, "blocks"},
	{"blocked_by", "is blocked by"},
	{"relates_to", "relates to"},
	{"parent_of", "is the parent of (epic → issue)"},
	{"subtask_of", "is a subtask of"},
	{"duplicates", "duplicates"},
	{"duplicated_by", "is duplicated by"},
}

// CanonLink приводит связь «from <typ> to» к хранимому виду.
func CanonLink(from int64, typ string, to int64) (kind string, src, dst int64, err error) {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "blocks":
		return LinkBlocks, from, to, nil
	case "blocked_by":
		return LinkBlocks, to, from, nil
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

// LinkUnits — граница транзакции сценариев связей.
type LinkUnits interface {
	Write(ctx context.Context, fn func(LinkScope) error) error
}

// linkPhrases — подписи события на каждой из сторон.
func linkPhrases(ctx context.Context, tx interface {
	TaskLabel(context.Context, int64) string
}, kind string, src, dst int64) (onSrc, onDst i18n.M) {
	ls, ld := tx.TaskLabel(ctx, src), tx.TaskLabel(ctx, dst)
	switch kind {
	case LinkBlocks:
		return Ev("ev.lk.blocks", ld), Ev("ev.lk.blocked_by", ls)
	case "parent":
		return Ev("ev.lk.subtask", ld), Ev("ev.lk.subtask_of", ls)
	case "duplicates":
		return Ev("ev.lk.duplicates", ld), Ev("ev.lk.duplicated_by", ls)
	}
	return Ev("ev.lk.relates", ld), Ev("ev.lk.relates", ls)
}

// hiddenLabel — вместо ключа и названия задачи, которой пишущий не видит.
var hiddenLabel = i18n.Key("err.link.hidden_issue")

// seenLabel — подпись соседа по связям для отказа: сосед может быть из невидимого проекта.
func seenLabel(ctx context.Context, tx LinkScope, id int64) any {
	if t, err := tx.LinkTarget(ctx, id); err != nil || !CanSee(ctx, t.Project) {
		return hiddenLabel
	}
	return tx.TaskLabel(ctx, id)
}

// linkable — задача есть и её проект не в архиве: связь пишет события на обе стороны, а задачи
// архивного проекта только для чтения.
func linkable(ctx context.Context, tx LinkScope, id int64) error {
	t, err := tx.LinkTarget(ctx, id)
	if err != nil {
		return err
	}
	if t.Archived && !CanSee(ctx, t.Project) {
		return i18n.Invalid("err.link.archived", hiddenLabel, hiddenLabel)
	}
	if t.Archived {
		return i18n.Invalid("err.link.archived", t.Project, tx.TaskLabel(ctx, id))
	}
	return nil
}

// reaches отвечает, достижима ли цель из start по рёбрам kind в направлении src→dst.
func reaches(ctx context.Context, tx LinkScope, kind string, start, goal int64) (bool, error) {
	seen := map[int64]bool{start: true}
	queue := []int64{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == goal {
			return true, nil
		}
		next, err := tx.LinkedFrom(ctx, kind, cur)
		if err != nil {
			return false, err
		}
		for _, d := range next {
			if !seen[d] {
				seen[d] = true
				queue = append(queue, d)
			}
		}
	}
	return false, nil
}

// CheckTypes — правила типов для задачи id и её ближайших соседей по иерархии: эпик без родителя,
// у подзадачи нет детей и родитель — не эпик. Вызывается после записи, внутри той же единицы работы:
// отказ откатывает всё.
func CheckTypes(ctx context.Context, tx LinkScope, id int64) error {
	f, err := tx.TypeFacts(ctx, id)
	if err != nil {
		return err
	}
	kids := 0
	for _, ids := range f.Kids {
		kids += len(ids)
	}
	switch f.Type {
	case "epic":
		if f.Parent != 0 {
			return i18n.Invalid("err.type.epic_parent", tx.TaskLabel(ctx, id), seenLabel(ctx, tx, f.Parent))
		}
		if len(f.Kids["subtask"]) > 0 {
			return i18n.Invalid("err.type.epic_subtasks", tx.TaskLabel(ctx, id), labelList(ctx, tx, f.Kids["subtask"]))
		}
	case "subtask":
		if kids > 0 {
			return i18n.Invalid("err.type.subtask_children", tx.TaskLabel(ctx, id), kids)
		}
		if f.ParentType == "epic" {
			return i18n.Invalid("err.type.subtask_epic_parent", tx.TaskLabel(ctx, id), seenLabel(ctx, tx, f.Parent))
		}
	}
	return nil
}

// labelList — подписи видимых задач через запятую; скрытые — одной общей подписью.
func labelList(ctx context.Context, tx LinkScope, ids []int64) any {
	var parts []string
	for _, id := range ids {
		if l, ok := seenLabel(ctx, tx, id).(string); ok {
			parts = append(parts, l)
		}
	}
	if len(parts) == 0 {
		return hiddenLabel
	}
	return strings.Join(parts, ", ")
}

// AddLink ставит связь «from <typ> to»; added == false — такая уже стояла. Вызывается и из единиц работы
// создания и правки задачи.
func AddLink(ctx context.Context, tx LinkScope, from int64, typ string, to int64, author string) (added bool, err error) {
	kind, src, dst, err := CanonLink(from, typ, to)
	if err != nil {
		return false, err
	}
	if src == dst {
		return false, i18n.Invalid("err.link.self")
	}
	for _, id := range []int64{src, dst} {
		if err := linkable(ctx, tx, id); err != nil {
			return false, err
		}
	}
	dup, err := tx.LinkExists(ctx, kind, src, dst)
	if err != nil || dup {
		return false, err
	}
	switch kind {
	case LinkBlocks, "parent":
		// Ребро src→dst замыкает цикл, если dst уже ведёт к src.
		cyc, err := reaches(ctx, tx, kind, dst, src)
		if err != nil {
			return false, err
		}
		if cyc {
			if kind == LinkBlocks {
				return false, i18n.Invalid("err.link.cycle_block", tx.TaskLabel(ctx, dst), tx.TaskLabel(ctx, src))
			}
			return false, i18n.Invalid("err.link.cycle_hierarchy", tx.TaskLabel(ctx, dst), tx.TaskLabel(ctx, src))
		}
	case "duplicates":
		// «A дублирует B» и «B дублирует A» вместе не значат ничего: какая из двух остаётся, было бы не сказать.
		back, err := tx.LinkExists(ctx, "duplicates", dst, src)
		if err != nil {
			return false, err
		}
		if back {
			return false, i18n.Invalid("err.link.mutual_dup", tx.TaskLabel(ctx, dst), tx.TaskLabel(ctx, src))
		}
	}
	if kind == "parent" {
		p, err := tx.ParentOf(ctx, dst)
		if err != nil {
			return false, err
		}
		if p != 0 {
			return false, i18n.Invalid("err.link.has_parent", tx.TaskLabel(ctx, dst), seenLabel(ctx, tx, p))
		}
	}
	if err := tx.InsertLink(ctx, kind, src, dst); err != nil {
		return false, err
	}
	if kind == "parent" {
		for _, id := range []int64{dst, src} {
			if err := CheckTypes(ctx, tx, id); err != nil {
				return false, err
			}
		}
	}
	onSrc, onDst := linkPhrases(ctx, tx, kind, src, dst)
	if err := tx.Emit(ctx, &EntryAppended{Task: src, Author: author, Event: Ev("ev.link_added", onSrc), Touch: true}); err != nil {
		return false, err
	}
	if err := tx.Emit(ctx, &EntryAppended{Task: dst, Author: author, Event: Ev("ev.link_added", onDst), Touch: true}); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveParent снимает связь с родителем при смене родителя правкой: событие пишется и ему, его проект
// в архиве — отказ, как у Unlink.
func RemoveParent(ctx context.Context, tx LinkScope, parent, id int64, author string) error {
	if err := linkable(ctx, tx, parent); err != nil {
		return err
	}
	if _, err := tx.DeleteLink(ctx, "parent", parent, id); err != nil {
		return err
	}
	onSrc, onDst := linkPhrases(ctx, tx, "parent", parent, id)
	if err := tx.Emit(ctx, &EntryAppended{Task: parent, Author: author, Event: Ev("ev.link_removed", onSrc), Touch: true}); err != nil {
		return err
	}
	return tx.Emit(ctx, &EntryAppended{Task: id, Author: author, Event: Ev("ev.link_removed", onDst), Touch: true})
}

// Link ставит связь; added говорит, была ли она вставлена (false — такая уже стояла).
func Link(ctx context.Context, u LinkUnits, from int64, typ string, to int64, author string) (added bool, err error) {
	author = AuthorOr(author)
	err = u.Write(ctx, func(tx LinkScope) error {
		var err error
		added, err = AddLink(ctx, tx, from, typ, to, author)
		return err
	})
	return added && err == nil, err
}

// Unlink снимает связь. Если сняли последний открытый блокер открытой задачи — пишем ей об этом так же,
// как при закрытии блокера.
func Unlink(ctx context.Context, u LinkUnits, from int64, typ string, to int64, author string) error {
	kind, src, dst, err := CanonLink(from, typ, to)
	if err != nil {
		return err
	}
	author = AuthorOr(author)
	return u.Write(ctx, func(tx LinkScope) error {
		for _, id := range []int64{src, dst} {
			if err := linkable(ctx, tx, id); err != nil && !errors.Is(err, i18n.ErrNotFound) {
				return err
			}
		}
		removed, err := tx.DeleteLink(ctx, kind, src, dst)
		if err != nil {
			return err
		}
		if !removed {
			return i18n.NotFound("err.nf.link")
		}
		onSrc, onDst := linkPhrases(ctx, tx, kind, src, dst)
		if err := tx.Emit(ctx, &EntryAppended{Task: src, Author: author, Event: Ev("ev.link_removed", onSrc), Touch: true}); err != nil {
			return err
		}
		if err := tx.Emit(ctx, &EntryAppended{Task: dst, Author: author, Event: Ev("ev.link_removed", onDst), Touch: true}); err != nil {
			return err
		}
		if kind != LinkBlocks {
			return nil
		}
		srcSt, err := tx.Category(ctx, src)
		if err != nil {
			return err
		}
		dstSt, err := tx.Category(ctx, dst)
		if err != nil {
			return err
		}
		open, err := tx.OpenBlockers(ctx, dst)
		if err != nil {
			return err
		}
		if !workflow.IsClosed(srcSt) && !workflow.IsClosed(dstSt) && len(open) == 0 {
			return tx.Emit(ctx, &EntryAppended{Task: dst, Author: author, Event: Ev("ev.no_blockers")})
		}
		return nil
	})
}
