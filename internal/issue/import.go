package issue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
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

// RunImport планирует вне блокировки записи, а под ней только сверяет, что доска та же, и пишет. План отличается от
// того, что видел человек (fingerprint), — отказ. Любая неудача не оставляет ни проекта, ни меток, ни задач.
func RunImport(ctx context.Context, reads ImportReads, units AdminRepo, b *intake.Batch, spec ImportSpec, fingerprint, author string) (*ImportPlan, error) {
	author = AuthorOr(author)
	facts, err := LoadImportFacts(ctx, reads, spec.Target, b)
	if err != nil {
		return nil, boardChanged(err)
	}
	plan, err := seenPlan(facts, b, spec, fingerprint)
	if err != nil {
		return nil, err
	}
	if create, _, _ := plan.Count(); create == 0 {
		return nil, i18n.Invalid("err.import.nothing")
	}
	digest := facts.digest()
	err = units.Write(ctx, func(atx AdminTx) error {
		fresh, err := LoadImportFacts(ctx, atx.ImportTx(), spec.Target, b)
		if err != nil {
			return boardChanged(err)
		}
		if fresh.digest() != digest {
			if plan, err = seenPlan(fresh, b, spec, fingerprint); err != nil {
				return err
			}
		}
		return writeImport(ctx, atx, plan, author)
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

// boardChanged: предпросмотр с теми же входными данными прошёл, значит отказ правил — из-за изменения доски.
func boardChanged(err error) error {
	if errors.Is(err, i18n.ErrInvalid) || errors.Is(err, i18n.ErrConflict) || errors.Is(err, i18n.ErrNotFound) {
		return i18n.Conflict("err.import.changed_why", i18n.Nested(err))
	}
	return err
}

func seenPlan(f ImportFacts, b *intake.Batch, spec ImportSpec, fingerprint string) (*ImportPlan, error) {
	p, err := PlanImport(f, b, spec)
	if err != nil {
		return nil, boardChanged(err)
	}
	if p.Fingerprint() != fingerprint {
		return nil, i18n.Conflict("err.import.changed")
	}
	return p, nil
}

func writeImport(ctx context.Context, atx AdminTx, p *ImportPlan, author string) error {
	tx, key := atx.ImportTx(), p.Project.Key
	if p.Project.New {
		if err := insertProject(ctx, atx.ProjectTx(), key, p.Project.Name, "", p.WorkflowID, p.Project.Prefix); err != nil {
			return err
		}
	}
	versions := map[string]int64{}
	for _, name := range p.NewVersions {
		id, err := atx.VersionTx().InsertVersion(ctx, key, name, "", "", "")
		if err != nil {
			return err
		}
		versions[name] = id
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
	var rows []ImportRow
	var at []int // номер в Issues для каждой строки rows
	overflow := false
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
		if it.Version != "" {
			if row.Version = it.VersionID; row.Version == 0 {
				row.Version = versions[it.Version]
			}
		}
		rows, at = append(rows, row), append(at, i)
		overflow = overflow || RankOverflow(rank)
		rank = RankAfter(rank)
	}
	created, err := tx.InsertImported(ctx, rows)
	if err != nil {
		return err
	}
	ids := make([]int64, len(p.Issues))
	source := ImportSourceName(p.Source)
	var tags []ImportTag
	var events []ImportEvent
	var said []ImportEntry
	var records []ImportRecord
	var aliases []KeyAlias
	assigned := map[string][]int64{}
	for n, i := range at {
		it, id := &p.Issues[i], created[n]
		ids[i] = id
		for _, t := range it.Labels {
			tags = append(tags, ImportTag{id, t})
		}
		events = append(events, ImportEvent{id, importedEvent(source, it)})
		for _, c := range it.Comments {
			said = append(said, ImportEntry{id, c.Text, or(c.At, now)})
		}
		records = append(records, ImportRecord{Project: key, Source: p.Source, Key: it.OrigKey, ID: it.OrigID,
			Task: id, Hashes: importHashes(it)})
		if it.Assignee != "" {
			assigned[it.Assignee] = append(assigned[it.Assignee], id)
		}
		if it.KeyAlias {
			aliases = append(aliases, KeyAlias{it.OrigKey, id})
		}
	}
	var links []ImportLink
	for i := range p.Issues {
		it := &p.Issues[i]
		parent := it.ParentTask
		if it.Parent >= 0 {
			parent = ids[it.Parent]
		}
		if ids[i] != 0 && parent != 0 {
			links = append(links, ImportLink{"parent", parent, ids[i]})
		}
	}
	id := func(e ImportEnd) int64 {
		if e.Row >= 0 {
			return ids[e.Row]
		}
		return e.Task
	}
	// Задачи прежних импортов получают связь с записью в журнале.
	var gained []ImportEvent
	for _, e := range p.Links {
		l := ImportLink{e.Kind, id(e.Src), id(e.Dst)}
		if e.Src.Row < 0 || e.Dst.Row < 0 {
			onSrc, onDst := linkPhrases(ctx, tx, l.Kind, l.Src, l.Dst)
			if e.Src.Row < 0 {
				gained = append(gained, ImportEvent{l.Src, Ev("ev.link_added", onSrc)})
			} else {
				gained = append(gained, ImportEvent{l.Dst, Ev("ev.link_added", onDst)})
			}
		}
		if l.Kind == linkRelates && l.Src > l.Dst {
			l.Src, l.Dst = l.Dst, l.Src
		}
		links = append(links, l)
	}
	if err := tx.AddImportedTags(ctx, tags); err != nil {
		return err
	}
	if err := tx.AppendImported(ctx, author, events); err != nil {
		return err
	}
	if err := tx.AppendImportedComments(ctx, author, said); err != nil {
		return err
	}
	// Первая запись журнала делает автора наблюдателем, а исполнителя при ней ещё нет — так никого не будят.
	if err := tx.RemoveImportWatchers(ctx, created); err != nil {
		return err
	}
	for _, who := range slices.Sorted(maps.Keys(assigned)) {
		if err := tx.SetImportedAssignee(ctx, who, assigned[who]); err != nil {
			return err
		}
	}
	if err := tx.RecordImports(ctx, records); err != nil {
		return err
	}
	if err := tx.RememberKeys(ctx, aliases); err != nil {
		return err
	}
	if err := tx.InsertImportedLinks(ctx, links); err != nil {
		return err
	}
	if err := tx.AppendImportedQuiet(ctx, author, gained); err != nil {
		return err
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
		points = strconv.Itoa(*it.Points)
	}
	b, _ := json.Marshal(map[string]string{
		"title": h(it.Title), "description": h(it.Desc), "type": h(it.Type), "status": h(it.Status),
		"priority": h(PriorityLabel(it.Priority)), "estimate": h(points), "assignee": h(it.Assignee),
		"due": h(it.Due), "labels": h(strings.Join(it.Labels, "\n")), "version": h(it.Version),
	})
	return string(b)
}
