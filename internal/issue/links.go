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

// LinkRepo — порт сценариев связей: права записи до единицы работы и сама единица.
type LinkRepo interface {
	// CheckWrite — запись во все перечисленные задачи; первая невидимая или read-only отклоняет всё.
	CheckWrite(ctx context.Context, ids ...int64) error
	Write(ctx context.Context, fn func(LinkTx) error) error
}

// LinkTarget — задача глазами правила связей: проект и признак архива.
type LinkTarget struct {
	Project  string
	Archived bool
}

// TypeFacts — окрестность задачи для правил типов: её тип, родитель и дети по типам (по возрастанию номера).
type TypeFacts struct {
	Type       string
	Parent     int64
	ParentType string
	Kids       map[string][]int64
}

// LinkTx — чтения и записи сценариев связей внутри единицы работы; решений в них нет.
type LinkTx interface {
	// Sink — события журнала обеих сторон связи.
	Sink
	TaskLabel(ctx context.Context, id int64) string
	// ParentOf — родитель по связи parent; 0, если его нет.
	ParentOf(ctx context.Context, id int64) (int64, error)
	// LinkTarget — задача есть (иначе NotFound) и в каком она проекте.
	LinkTarget(ctx context.Context, id int64) (LinkTarget, error)
	LinkExists(ctx context.Context, kind string, src, dst int64) (bool, error)
	// LinkedFrom — концы рёбер kind, исходящих из src.
	LinkedFrom(ctx context.Context, kind string, src int64) ([]int64, error)
	InsertLink(ctx context.Context, kind string, src, dst int64) error
	// DeleteLink удаляет ребро; false — такого не было.
	DeleteLink(ctx context.Context, kind string, src, dst int64) (bool, error)
	TypeFacts(ctx context.Context, id int64) (TypeFacts, error)
	// Category — категория статуса задачи.
	Category(ctx context.Context, id int64) (string, error)
	OpenBlockers(ctx context.Context, id int64) ([]int64, error)
}

// linkPhrases — подписи события на каждой из сторон.
func linkPhrases(ctx context.Context, tx LinkTx, kind string, src, dst int64) (onSrc, onDst i18n.M) {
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

// linkable — задача есть и её проект не в архиве: связь пишет события на обе стороны, а задачи
// архивного проекта только для чтения.
func linkable(ctx context.Context, tx LinkTx, id int64) error {
	t, err := tx.LinkTarget(ctx, id)
	if err != nil {
		return err
	}
	if t.Archived {
		return i18n.Invalid("err.link.archived", t.Project, tx.TaskLabel(ctx, id))
	}
	return nil
}

// reaches отвечает, достижима ли цель из start по рёбрам kind в направлении src→dst.
func reaches(ctx context.Context, tx LinkTx, kind string, start, goal int64) (bool, error) {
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
func CheckTypes(ctx context.Context, tx LinkTx, id int64) error {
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
			return i18n.Invalid("err.type.epic_parent", tx.TaskLabel(ctx, id), tx.TaskLabel(ctx, f.Parent))
		}
		if len(f.Kids["subtask"]) > 0 {
			return i18n.Invalid("err.type.epic_subtasks", tx.TaskLabel(ctx, id), labelList(ctx, tx, f.Kids["subtask"]))
		}
	case "subtask":
		if kids > 0 {
			return i18n.Invalid("err.type.subtask_children", tx.TaskLabel(ctx, id), kids)
		}
		if f.ParentType == "epic" {
			return i18n.Invalid("err.type.subtask_epic_parent", tx.TaskLabel(ctx, id), tx.TaskLabel(ctx, f.Parent))
		}
	}
	return nil
}

func labelList(ctx context.Context, tx LinkTx, ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = tx.TaskLabel(ctx, id)
	}
	return strings.Join(parts, ", ")
}

// AddLink ставит связь «from <typ> to»; added == false — такая уже стояла. Вызывается и из единиц работы
// создания и правки задачи.
func AddLink(ctx context.Context, tx LinkTx, from int64, typ string, to int64, author string) (added bool, err error) {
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
			return false, i18n.Invalid("err.link.has_parent", tx.TaskLabel(ctx, dst), tx.TaskLabel(ctx, p))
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
func RemoveParent(ctx context.Context, tx LinkTx, parent, id int64, author string) error {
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
func Link(ctx context.Context, r LinkRepo, from int64, typ string, to int64, author string) (added bool, err error) {
	if err := r.CheckWrite(ctx, from, to); err != nil {
		return false, err
	}
	author = AuthorOr(author)
	err = r.Write(ctx, func(tx LinkTx) error {
		var err error
		added, err = AddLink(ctx, tx, from, typ, to, author)
		return err
	})
	return added && err == nil, err
}

// Unlink снимает связь. Если сняли последний открытый блокер открытой задачи — пишем ей об этом так же,
// как при закрытии блокера.
func Unlink(ctx context.Context, r LinkRepo, from int64, typ string, to int64, author string) error {
	if err := r.CheckWrite(ctx, from, to); err != nil {
		return err
	}
	kind, src, dst, err := CanonLink(from, typ, to)
	if err != nil {
		return err
	}
	author = AuthorOr(author)
	return r.Write(ctx, func(tx LinkTx) error {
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
