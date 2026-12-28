package issue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/intake"
)

// Импорт пишет мимо правил создания: статус любой, даты из источника, переходы, WIP и DoR/DoD не применяются.
// Пределы полей, типы и иерархия соблюдены планом. Уведомлений, упоминаний и подписки автора импорта нет.

// PreviewImport строит план, ничего не записывая.
func PreviewImport(ctx context.Context, r ImportReads, b *intake.Batch, spec ImportSpec) (*ImportPlan, error) {
	facts, err := LoadImportFacts(ctx, r, spec.Target, b)
	if err != nil {
		return nil, err
	}
	return PlanImport(facts, b, spec)
}

// RunImport строит план заново внутри одной единицы работы и записывает его, если он тот же, что видел человек
// (fingerprint). Любая неудача не оставляет ни проекта, ни меток, ни задач.
func RunImport(ctx context.Context, r AdminRepo, b *intake.Batch, spec ImportSpec, fingerprint, author string) (plan *ImportPlan, err error) {
	author = AuthorOr(author)
	err = r.Write(ctx, func(atx AdminTx) error {
		tx := atx.ImportTx()
		if plan, err = PreviewImport(ctx, tx, b, spec); err != nil {
			// Предпросмотр этими же входными данными прошёл, значит изменилась доска.
			return i18n.Conflict("err.import.changed_why", i18n.Nested(err))
		}
		if plan.Fingerprint() != fingerprint {
			return i18n.Conflict("err.import.changed")
		}
		if create, _, _ := plan.Count(); create == 0 {
			return i18n.Invalid("err.import.nothing")
		}
		return writeImport(ctx, atx, plan, author)
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func writeImport(ctx context.Context, atx AdminTx, p *ImportPlan, author string) error {
	tx, key := atx.ImportTx(), p.Project.Key
	if p.Project.New {
		if err := insertProject(ctx, atx.ProjectTx(), key, p.Project.Name, "", p.WorkflowID, p.Project.Prefix); err != nil {
			return err
		}
	}
	lt := atx.LabelTx()
	for _, l := range p.NewLabels {
		if err := lt.InsertQuickLabel(ctx, l); err != nil {
			return err
		}
	}
	rank, err := tx.NextRank(ctx)
	if err != nil {
		return err
	}
	now := atx.Stamp()
	ids := make([]int64, len(p.Issues))
	overflow := false
	source := ImportSourceName(p.Source)
	for i := range p.Issues {
		it := &p.Issues[i]
		if it.Skip || it.Failed {
			continue
		}
		row := ImportRow{Title: it.Title, Description: it.Desc, Project: key, Status: it.Status, Priority: it.Priority,
			Due: it.Due, Points: it.Points, Rank: rank, Type: it.Type, Seq: it.Seq,
			Created: or(it.Created, now), Updated: or(it.Updated, now)}
		if it.Closed {
			row.Done = or(it.Done, now)
		}
		id, err := tx.InsertImported(ctx, row)
		if err != nil {
			return err
		}
		ids[i] = id
		overflow = overflow || RankOverflow(rank)
		rank = RankAfter(rank)
		if err := tx.AddTags(ctx, id, it.Labels); err != nil {
			return err
		}
		if err := atx.Emit(ctx, &EntryAppended{Task: id, Author: author, Event: importedEvent(source, it)}); err != nil {
			return err
		}
		// Первая запись журнала делает автора наблюдателем, а исполнителя при ней ещё нет — так никого не будят.
		if err := tx.RemoveWatchers(ctx, id); err != nil {
			return err
		}
		if it.Assignee != "" {
			if err := tx.SetImportedAssignee(ctx, id, it.Assignee); err != nil {
				return err
			}
		}
		if err := tx.RecordImport(ctx, ImportRecord{Project: key, Source: p.Source, Key: it.OrigKey, ID: it.OrigID,
			Task: id, Hashes: importHashes(it)}); err != nil {
			return err
		}
		if it.KeyAlias {
			if err := tx.RememberKey(ctx, it.OrigKey, id); err != nil {
				return err
			}
		}
	}
	for i := range p.Issues {
		it := &p.Issues[i]
		parent := it.ParentTask
		if it.Parent >= 0 {
			parent = ids[it.Parent]
		}
		if ids[i] == 0 || parent == 0 {
			continue
		}
		if err := tx.InsertLink(ctx, "parent", parent, ids[i]); err != nil {
			return err
		}
	}
	if err := tx.SetNextNumber(ctx, key, p.NextNumber); err != nil {
		return err
	}
	if overflow {
		if err := tx.Rebalance(ctx); err != nil {
			return err
		}
	}
	create, skip, fail := p.Count()
	what := Ev("au.imported", source, create, skip, fail, len(p.NewLabels))
	if p.Project.New {
		what = Ev("au.imported_new", source, create, skip, fail, len(p.NewLabels), p.Project.Name, p.Project.Prefix)
	}
	return atx.Audit(ctx, author, ProjectSubject(key), what)
}

// ImportSourceName — как источник называется в тексте.
func ImportSourceName(s string) string {
	if s == intake.SourceJira {
		return "Jira"
	}
	return "CSV"
}

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func importedEvent(source string, it *ImportIssue) i18n.M {
	part := func(key, v string) any {
		if v == "" {
			return ""
		}
		return Ev(key, v)
	}
	return Ev("ev.imported", source, part("ev.imported_key", it.OrigKey), part("ev.imported_reporter", it.Reporter))
}

// importHashes — отпечатки записанных значений по полям.
func importHashes(it *ImportIssue) string {
	h := func(v string) string {
		sum := sha256.Sum256([]byte(v))
		return hex.EncodeToString(sum[:8])
	}
	points := ""
	if it.Points != nil {
		points = PriorityLabel(*it.Points)
	}
	b, _ := json.Marshal(map[string]string{
		"title": h(it.Title), "description": h(it.Desc), "type": h(it.Type), "status": h(it.Status),
		"priority": h(PriorityLabel(it.Priority)), "estimate": h(points), "assignee": h(it.Assignee),
		"due": h(it.Due), "labels": h(strings.Join(it.Labels, "\n")),
	})
	return string(b)
}
