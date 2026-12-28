package service

import (
	"context"
	"encoding/csv"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/intake"
	"github.com/menkar-dev/doska/internal/issue"
)

const (
	importSamples  = 3
	importFirst    = 20
	importCellView = 100
)

// ImportService — импорт задач из CSV. Файл не хранится: каждый вызов получает его заново.
type ImportService struct {
	reads issue.ImportReads
	units issue.AdminRepo
}

func NewImportService(reads issue.ImportReads, units issue.AdminRepo) *ImportService {
	return &ImportService{reads: reads, units: units}
}

func (s *Service) Import() *ImportService { return s.imports }

// Allowed — только глобальный администратор человеком: вход в интерфейс, личный токен администратора или доска без
// токена. Общий токен, токены агентов и MCP — отказ.
func (s *ImportService) Allowed(ctx context.Context) error {
	w, a := issue.WriterOf(ctx), ActorOf(ctx)
	ok := a.Via == ViaUI || a.Via == ViaREST
	if w == nil {
		ok = a.Via == ViaUI
	} else {
		// Принципал есть только у человека: агенту по личному токену кладётся один пишущий.
		ok = ok && w.Admin && issue.PrincipalOf(ctx) != nil
	}
	if !ok {
		return i18n.Forbidden("err.import.admins")
	}
	return nil
}

// parsedImport — файл, прочитанный и отображённый по решениям человека.
type parsedImport struct {
	table   *intake.Table
	mapping []string
	dates   intake.DateGuess
	format  string
	text    string
	batch   *intake.Batch
}

func parseImport(data []byte, o ImportOptionsDTO) (*parsedImport, error) {
	var ro intake.ReadOptions
	if o.Delimiter != "" {
		r := []rune(o.Delimiter)
		if len(r) != 1 || !slices.Contains(intake.Delimiters, r[0]) {
			return nil, i18n.Invalid("err.import.delimiter")
		}
		ro.Delimiter = r[0]
	}
	ro.Encoding = o.Encoding
	t, err := intake.Read(data, ro)
	if err != nil {
		return nil, err
	}
	loc := time.UTC
	if o.TimeZone != "" {
		if loc, err = time.LoadLocation(o.TimeZone); err != nil {
			return nil, i18n.Invalid("err.import.time_zone", o.TimeZone)
		}
	}
	p := &parsedImport{table: t}
	if o.Columns == nil {
		p.mapping = intake.Guess(t.Header)
	} else {
		p.mapping = intake.NormMapping(t.Header, o.Columns)
	}
	p.dates = intake.SuggestDates(intake.DateValues(t, p.mapping))
	if p.format = o.DateFormat; p.format == "" {
		p.format = p.dates.Format
	} else if !slices.Contains(intake.DateFormats(), p.format) {
		return nil, i18n.Invalid("err.import.date_format", p.format)
	}
	switch o.TextFormat {
	case intake.TextJira, intake.TextPlain:
		p.text = o.TextFormat
	case "":
		if p.text = intake.TextPlain; intake.Recognise(t.Header) == intake.SourceJira {
			p.text = intake.TextJira
		}
	default:
		return nil, i18n.Invalid("err.import.text_format")
	}
	for _, v := range o.LinkTypes {
		if v != issue.LinkSkip && v != "relates_to" {
			return nil, i18n.Invalid("err.import.form")
		}
	}
	p.batch = intake.Convert(t, p.mapping, p.format, loc, p.text)
	return p, nil
}

// ready — сопоставление достаточно для плана.
func (p *parsedImport) ready() error {
	if !intake.Has(p.mapping, intake.FTitle) {
		return i18n.Invalid("err.import.no_title")
	}
	if p.format == "" && p.dates.Total > 0 {
		return i18n.Invalid("err.import.dates_unclear")
	}
	return nil
}

func importSpec(o ImportOptionsDTO) issue.ImportSpec {
	t := o.Target
	return issue.ImportSpec{
		Target:      issue.ImportTarget{New: t.New, Key: t.Key, Name: t.Name, Prefix: t.Prefix, WorkflowID: t.WorkflowID},
		KeepNumbers: o.KeepNumbers, CreateLabels: o.CreateLabels,
		Statuses: o.Statuses, Types: o.Types, Priorities: o.Priorities, Estimates: o.Estimates, People: o.People,
		LinkTypes: o.LinkTypes, SprintLabel: o.SprintLabel,
	}
}

// Analyze читает файл и предлагает сопоставление. Проект назначения может быть ещё не заполнен.
func (s *ImportService) Analyze(ctx context.Context, data []byte, o ImportOptionsDTO) (*ImportAnalysisDTO, error) {
	if err := s.Allowed(ctx); err != nil {
		return nil, err
	}
	p, err := parseImport(data, o)
	if err != nil {
		return nil, err
	}
	t, b, lang := p.table, p.batch, i18n.LangOfCtx(ctx)
	out := &ImportAnalysisDTO{Source: b.Source, Issues: len(t.Rows), Delimiter: string(t.Delimiter), Encoding: t.Encoding,
		Fields: intake.Fields, TextFormat: p.text,
		Dates: ImportDatesDTO{Format: p.format, Candidates: p.dates.Candidates, Formats: intake.DateFormats(), Total: p.dates.Total}}
	for col, name := range t.Header {
		c := ImportColumnDTO{Name: name, Field: p.mapping[col], Samples: []string{}}
		for row := range t.Rows {
			if v := strings.TrimSpace(t.Cell(row, col)); v != "" {
				if r := []rune(v); len(r) > importCellView {
					v = string(r[:importCellView]) + "…"
				}
				if c.Samples = append(c.Samples, v); len(c.Samples) == importSamples {
					break
				}
			}
		}
		out.Columns = append(out.Columns, c)
	}
	for _, v := range intake.DateValues(t, p.mapping) {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		out.Dates.Example = v
		if d, ok := intake.ParseDate(v, p.format, time.UTC); ok {
			out.Dates.ExampleAs = d.Format("2006-01-02")
		}
		// Пример с двумя прочтениями интереснее любого: сначала день больше 12.
		if d, ok := intake.ParseDate(v, p.format, time.UTC); ok && d.Day() > 12 {
			break
		}
	}

	target := importSpec(o).Target
	target.Key = strings.TrimSpace(target.Key)
	kept := false
	wid, next, prefix := target.WorkflowID, int64(1), strings.ToUpper(strings.TrimSpace(target.Prefix))
	others, retired, err := s.reads.UsedPrefixes(ctx, target.Key)
	if err != nil {
		return nil, err
	}
	filePrefix, _ := issue.FilePrefix(b)
	out.FilePrefix = filePrefix
	out.PrefixTaken = slices.Contains(others, filePrefix) || slices.Contains(retired, filePrefix)
	if !target.New && target.Key != "" {
		d, found, err := s.reads.ProjectDetail(ctx, target.Key)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, i18n.NotFound("err.nf.project", target.Key)
		}
		prefix = d.Prefix
		if wid, _, err = s.reads.ProjectWorkflowID(ctx, target.Key); err != nil {
			return nil, err
		}
		if next, err = s.reads.NextNumber(ctx, target.Key); err != nil {
			return nil, err
		}
		imported, err := s.reads.Imported(ctx, target.Key)
		if err != nil {
			return nil, err
		}
		kept = issue.KeptNumbers(imported, target.Key, prefix)
	} else if prefix == "" && !out.PrefixTaken {
		prefix = filePrefix
	}
	_, why := issue.KeepNumbers(b, prefix, next, kept)
	if out.KeepPossible = why == ""; !out.KeepPossible {
		out.KeepWhy = i18n.Tr(lang, "import.keep."+why)
		if out.PrefixTaken && why == issue.KeepPrefix {
			out.KeepWhy = i18n.Tr(lang, "import.keep.prefix_taken", filePrefix)
		}
	}
	if wid == 0 {
		if wid, err = s.reads.DefaultWorkflowID(ctx); err != nil {
			return nil, err
		}
	}
	w, err := issue.LoadWorkflow(ctx, s.reads, wid)
	if err != nil {
		return nil, err
	}
	for _, st := range w.Statuses {
		out.StatusList = append(out.StatusList, ImportOptionDTO{st.Key, st.Label})
	}
	for _, ty := range issue.TaskTypes {
		out.TypeList = append(out.TypeList, ImportOptionDTO{ty.Key, issue.TypeName(lang, ty.Key)})
	}
	for _, v := range issue.PointScale {
		out.PointList = append(out.PointList, ImportOptionDTO{strconv.Itoa(v), strconv.Itoa(v)})
	}
	users, err := s.reads.Users(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if !u.Disabled {
			label := u.Name
			if label == "" || label == u.Author {
				label = u.Author
			} else {
				label += " (" + u.Author + ")"
			}
			out.PersonList = append(out.PersonList, ImportOptionDTO{u.Author, label})
		}
	}

	values := func(get func(*intake.Item) string, suggest func(string) string) []ImportValueDTO {
		list := []ImportValueDTO{}
		for _, c := range b.Values(func(it *intake.Item) []string {
			if v := get(it); v != "" {
				return []string{v}
			}
			return nil
		}) {
			list = append(list, ImportValueDTO{c.Value, c.Count, suggest(c.Value)})
		}
		return list
	}
	resolved := issue.ResolvedStatuses(b)
	out.Statuses = values(func(it *intake.Item) string { return it.Status },
		func(v string) string { return issue.SuggestImportStatus(w, v, resolved[v]) })
	out.Types = values(func(it *intake.Item) string { return it.Type }, intake.Type)
	out.Priorities = values(func(it *intake.Item) string { return it.Priority },
		func(v string) string { p, _ := intake.Priority(v); return p })
	out.Estimates = values(func(it *intake.Item) string { return it.Estimate },
		func(v string) string { return intake.Estimate(v, issue.PointScale) })
	out.People = values(func(it *intake.Item) string { return it.Assignee },
		func(v string) string { return issue.SuggestPerson(users, v) })

	have, err := s.reads.LabelNames(ctx)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, l := range have {
		known[l.Key], known[strings.ToLower(l.Name)] = true, true
	}
	links := []ImportValueDTO{}
	for _, c := range b.Values(func(it *intake.Item) []string {
		var out []string
		for _, l := range it.Links {
			if issue.LinkKind(l.Type) == "" {
				out = append(out, l.Type)
			}
		}
		return out
	}) {
		links = append(links, ImportValueDTO{c.Value, c.Count, ""})
	}
	out.LinkTypes = links
	seen := map[string]bool{}
	for _, it := range b.Items {
		out.HasSprints = out.HasSprints || len(it.Sprints) > 0
		raw := it.Labels
		if n := len(it.Sprints); n > 0 && o.SprintLabel {
			raw = append(slices.Clip(raw), it.Sprints[n-1])
		}
		for _, t := range issue.NormTags(raw) {
			if !known[t] && !seen[t] && len([]rune(t)) <= 60 {
				seen[t] = true
			}
		}
	}
	out.NewLabels = len(seen)
	return out, nil
}

// Preview строит план и ничего не записывает.
func (s *ImportService) Preview(ctx context.Context, data []byte, o ImportOptionsDTO) (*ImportPreviewDTO, error) {
	if err := s.Allowed(ctx); err != nil {
		return nil, err
	}
	p, err := parseImport(data, o)
	if err == nil {
		err = p.ready()
	}
	if err != nil {
		return nil, err
	}
	plan, err := issue.PreviewImport(ctx, s.reads, p.batch, importSpec(o))
	if err != nil {
		return nil, err
	}
	lang := i18n.LangOfCtx(ctx)
	out := &ImportPreviewDTO{Fingerprint: plan.Fingerprint(), NewLabels: len(plan.NewLabels), First: []ImportSampleDTO{}}
	out.Create, out.Skip, out.Fail = plan.Count()
	out.ImportCountsDTO = importCounts(plan)
	out.Notes, out.Warnings = importNotes(lang, plan)
	out.List = importList(lang, plan)
	if !plan.HasKey {
		out.Hints = append(out.Hints, i18n.Tr(lang, "import.hint.no_key"))
	}
	if plan.PrefixTaken {
		out.Hints = append(out.Hints, i18n.Tr(lang, "import.hint.prefix_taken", plan.FilePrefix))
	}
	if plan.SprintsLeft > 0 {
		out.Hints = append(out.Hints, i18n.Tr(lang, "import.hint.sprints", strconv.Itoa(plan.SprintsLeft)))
	}
	if plan.Project.New {
		out.Hints = append(out.Hints, i18n.Tr(lang, "import.hint.agents", plan.Project.Key))
	}
	for i := range plan.Issues {
		it := &plan.Issues[i]
		if it.Skip || it.Failed {
			continue
		}
		if len(out.First) == importFirst {
			break
		}
		out.First = append(out.First, ImportSampleDTO{Key: plan.Project.Prefix + "-" + strconv.FormatInt(it.Seq, 10),
			Type: issue.TypeName(lang, it.Type), Title: it.Title, Status: it.StatusLabel,
			Priority: issue.PriorityLabel(it.Priority), Estimate: it.Points, Assignee: it.Assignee})
	}
	return out, nil
}

// Run импортирует то, что показал предпросмотр с отпечатком o.Fingerprint.
func (s *ImportService) Run(ctx context.Context, data []byte, o ImportOptionsDTO) (*ImportResultDTO, error) {
	if err := s.Allowed(ctx); err != nil {
		return nil, err
	}
	p, err := parseImport(data, o)
	if err == nil {
		err = p.ready()
	}
	if err != nil {
		return nil, err
	}
	if o.Fingerprint == "" {
		return nil, i18n.Invalid("err.import.preview_first")
	}
	plan, err := issue.RunImport(ctx, s.reads, s.units, p.batch, importSpec(o), o.Fingerprint, issue.AuditWho(ctx))
	if err != nil {
		return nil, err
	}
	lang := i18n.LangOfCtx(ctx)
	out := &ImportResultDTO{Project: plan.Project.Key, List: importList(lang, plan)}
	out.Imported, out.Skipped, out.Failed = plan.Count()
	out.ImportCountsDTO = importCounts(plan)
	out.Notes, _ = importNotes(lang, plan)
	return out, nil
}

func importCounts(p *issue.ImportPlan) ImportCountsDTO {
	s := p.Stats()
	return ImportCountsDTO{s.Comments, s.Links, s.Versions, len(p.NewVersions), s.Attachments}
}

// importNotes группирует предупреждения по виду в порядке первого появления; второе — сколько их всего.
func importNotes(lang string, p *issue.ImportPlan) ([]ImportNoteDTO, int) {
	at := map[string]int{}
	out := []ImportNoteDTO{}
	warnings := 0
	for _, n := range p.Notes {
		i, ok := at[n.Kind]
		if !ok {
			i = len(out)
			at[n.Kind] = i
			out = append(out, ImportNoteDTO{Kind: n.Kind, Title: i18n.Tr(lang, "import.note."+n.Kind)})
		}
		out[i].Count++
		out[i].Rows = append(out[i].Rows, ImportNoteRowDTO{n.Row, n.Key, n.Detail})
		if n.Kind != issue.ImpSkipImported && n.Kind != issue.ImpEmptyTitle && n.Kind != issue.ImpDuplicateKey {
			warnings++
		}
	}
	return out, warnings
}

// sheetCell — значение, которое табличный редактор не исполнит как формулу.
func sheetCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r\n＝＋－＠", []rune(v)[0]) {
		return "'" + v
	}
	return v
}

// importList — список «что не перенесено» для скачивания.
func importList(lang string, p *issue.ImportPlan) string {
	var b strings.Builder
	w := csv.NewWriter(&b)
	w.Write([]string{i18n.Tr(lang, "import.col.row"), i18n.Tr(lang, "import.col.key"), i18n.Tr(lang, "import.col.what"), i18n.Tr(lang, "import.col.detail")})
	for _, n := range p.Notes {
		w.Write([]string{strconv.Itoa(n.Row), sheetCell(n.Key), i18n.Tr(lang, "import.note."+n.Kind), sheetCell(n.Detail)})
	}
	w.Flush()
	return b.String()
}
