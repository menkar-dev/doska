package issue

// План импорта: что будет создано, пропущено и что не переносится. Его строят и предпросмотр, и сам импорт — из одних
// чтений и одним кодом, поэтому разойтись они могут только из-за изменения доски, а это видно по отпечатку плана.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/intake"
	"github.com/menkar-dev/doska/internal/workflow"
)

// ImportTarget — куда импортировать: новый проект или существующий (тогда важен только Key).
type ImportTarget struct {
	New        bool
	Key, Name  string
	Prefix     string // пусто — префикс файла, если свободен, иначе выведенный из ключа
	WorkflowID int64  // 0 — процесс по умолчанию
}

// ImportSpec — решения человека. Значения словарей, которых в карте нет, берутся из предложения (кроме статуса,
// которому нечего предложить, — это отказ).
type ImportSpec struct {
	Target       ImportTarget
	KeepNumbers  bool
	CreateLabels bool
	Statuses     map[string]string // значение файла → ключ статуса
	Types        map[string]string // → тип Doska
	Priorities   map[string]string // → P0–P3
	Estimates    map[string]string // → значение шкалы или пусто
	People       map[string]string // → исполнитель или пусто
	LinkTypes    map[string]string // прочий тип связи → LinkSkip или «relates to»
	SprintLabel  bool              // имя последнего спринта становится меткой
}

// Виды пропусков, отказов и предупреждений.
const (
	ImpSkipImported   = "already_imported"
	ImpEmptyTitle     = "empty_title"
	ImpDuplicateKey   = "duplicate_key"
	ImpTitleCut       = "title_cut"
	ImpDescCut        = "description_cut"
	ImpBadDate        = "bad_date"
	ImpNoResolved     = "closed_without_resolved"
	ImpPriority       = "unknown_priority"
	ImpPerson         = "person_unmatched"
	ImpEstimate       = "estimate_changed"
	ImpLabelLong      = "label_too_long"
	ImpLabelSkipped   = "label_not_created"
	ImpParentEpic     = "parent_of_epic"
	ImpParentSubEpic  = "parent_subtask_epic"
	ImpParentSub      = "parent_is_subtask"
	ImpParentMissing  = "parent_missing"
	ImpParentCycle    = "parent_cycle"
	ImpRenumbered     = "number_taken"
	ImpDateFuture     = "date_future"
	ImpResolvedEarly  = "resolved_before_created"
	ImpLabelsPerIssue = "labels_per_issue"
	ImpLabelsPerFile  = "labels_per_file"
	ImpCommentCut     = "comment_cut"
	ImpCommentWhole   = "comment_whole"
	ImpLinkMissing    = "link_missing"
	ImpLinkCycle      = "link_cycle"
	ImpLinkSelf       = "link_self"
	ImpLinkMutual     = "link_mutual_dup"
	ImpLinkSkipped    = "link_skipped"
	ImpLinkEarlier    = "link_earlier"
	ImpVersionExtra   = "version_extra"
	ImpVersionDone    = "version_released"
	ImpVersionBad     = "version_bad"
	ImpVersionsMany   = "versions_per_file"
	ImpAttachment     = "attachment_left"
	maxNewVersions    = 200
	maxImportLabelLen = 60
	// Пределы меток: на задачу и новых на весь файл.
	maxIssueLabels = 50
	maxNewLabels   = 500
)

// Почему нельзя сохранить номера.
const (
	KeepNoKeys   = "no_keys"
	KeepPrefixes = "many_prefixes"
	KeepPrefix   = "prefix_differs"
	KeepNumbered = "already_numbered"
)

// ImportNote — одна строка списка предупреждений.
type ImportNote struct {
	Kind   string
	Row    int
	Key    string
	Detail string
}

// ImportIssue — что станет с одной записью файла.
type ImportIssue struct {
	Row      int
	OrigKey  string
	OrigID   string
	Skip     bool
	Moved    bool // пропущенная теперь лежит в другом проекте: родителем ей здесь не быть
	Failed   bool
	Existing int64 // задача прошлого импорта у пропущенной

	Seq                                    int64
	Title, Desc, Type, Status, StatusLabel string
	Priority                               int
	Points                                 *int
	Assignee, Due                          string
	Created, Updated, Done                 string // пусто в Created/Updated — момент импорта
	Closed                                 bool
	Labels                                 []string
	Reporter                               string
	KeyAlias                               bool // исходный ключ идёт в task_keys
	Parent                                 int  // номер в Issues родителя из этого файла, -1 — нет
	ParentTask                             int64
	Version                                string // имя версии; пусто — без неё
	VersionID                              int64  // 0 — версию заведёт импорт
	Comments                               []ImportComment
	Attached                               int
}

// ImportPlan — итог планирования; записывается без новых решений.
type ImportPlan struct {
	Project    ImportTarget
	WorkflowID int64
	Source     string
	Keep       bool
	// KeepWhy — почему номера сохранить нельзя; пусто — можно.
	KeepWhy    string
	FilePrefix string
	// PrefixTaken — префикс файла занят другим проектом: исходные ключи только показываются.
	PrefixTaken bool
	HasKey      bool
	NextNumber  int64
	Issues      []ImportIssue
	Notes       []ImportNote
	NewLabels   []string
	NewVersions []string
	Links       []ImportEdge
	// SprintsLeft — сколько создаваемых задач были в спринте, а он не переносится.
	SprintsLeft int
}

// ImportStats — сколько переносится сверх самих задач и сколько вложений остаётся.
type ImportStats struct{ Comments, Links, Versions, Attachments int }

func (p *ImportPlan) Stats() ImportStats {
	s := ImportStats{Links: len(p.Links)}
	versions := map[string]bool{}
	for i := range p.Issues {
		it := &p.Issues[i]
		s.Comments += len(it.Comments)
		s.Attachments += it.Attached
		if it.Version != "" {
			versions[it.Version] = true
		}
	}
	s.Versions = len(versions)
	return s
}

// Count — сколько записей будет создано, пропущено и не импортировано.
func (p *ImportPlan) Count() (create, skip, fail int) {
	for i := range p.Issues {
		switch {
		case p.Issues[i].Skip:
			skip++
		case p.Issues[i].Failed:
			fail++
		default:
			create++
		}
	}
	return
}

// Fingerprint — отпечаток решений плана: в нём нет ни времени построения, ни рангов.
func (p *ImportPlan) Fingerprint() string {
	b, err := json.Marshal(p)
	if err != nil {
		panic(err) // в плане только строки, числа и срезы
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ImportFacts — что доска говорит о цели: статусы, люди, метки и прошлые импорты.
type ImportFacts struct {
	Target   ImportTarget // с заполненными ключом, именем и префиксом
	Workflow *workflow.Workflow
	Users    []*User
	Labels   []Label
	Imported []ImportedRec
	Next     int64
	Used     map[int64]bool  // занятые номера проекта с его префиксом
	Taken    map[string]bool // префиксы, занятые другими проектами
	Versions []ImportVersion // версии проекта; читаются, только если в файле есть версии
	Blocks   []ImportBlock   // блокировки доски; читаются, только если в файле есть связи
	Now      string          `json:"-"`
}

// digest — отпечаток прочитанного с доски: тот же — и план тот же.
func (f ImportFacts) digest() string {
	b, err := json.Marshal(f)
	if err != nil {
		panic(err) // в фактах только данные
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// KeptNumbers — импортировали ли в проект раньше с сохранением номеров.
func KeptNumbers(imported []ImportedRec, project, prefix string) bool {
	return slices.ContainsFunc(imported, func(r ImportedRec) bool {
		return r.Project == project && r.Key == prefix+"-"+strconv.FormatInt(r.Seq, 10)
	})
}

var reImportKey = regexp.MustCompile(`^([A-Z][A-Z0-9]{1,9})-([1-9][0-9]{0,8})$`)

// FilePrefix — общий префикс ключей файла; пусто и причина — его нет.
func FilePrefix(b *intake.Batch) (prefix, why string) {
	for _, it := range b.Items {
		m := reImportKey.FindStringSubmatch(it.Key)
		if m == nil {
			return "", KeepNoKeys
		}
		if prefix != "" && m[1] != prefix {
			return "", KeepPrefixes
		}
		prefix = m[1]
	}
	if prefix == "" {
		return "", KeepNoKeys
	}
	return prefix, ""
}

// KeepNumbers — префикс файла и причина, по которой номера нельзя сохранить в проекте с префиксом target,
// получающем следующий номер next (kept — номера в нём уже сохраняли); пусто — можно.
func KeepNumbers(b *intake.Batch, target string, next int64, kept bool) (prefix, why string) {
	prefix, why = FilePrefix(b)
	switch {
	case why != "":
	case prefix != target:
		why = KeepPrefix
	case next != 1 && !kept:
		why = KeepNumbered
	}
	return prefix, why
}

// LoadImportFacts читает всё, на чём решается план, и проверяет цель.
func LoadImportFacts(ctx context.Context, r ImportReads, t ImportTarget, b *intake.Batch) (ImportFacts, error) {
	f := ImportFacts{Next: 1, Now: r.Stamp()}
	t.Key = strings.TrimSpace(t.Key)
	var wid int64
	d, found, err := r.ProjectDetail(ctx, t.Key)
	if err != nil {
		return f, err
	}
	others, retired, err := r.UsedPrefixes(ctx, t.Key)
	if err != nil {
		return f, err
	}
	f.Taken = map[string]bool{}
	for _, p := range append(others, retired...) {
		f.Taken[p] = true
	}
	if t.New {
		if !reProjectKey.MatchString(t.Key) {
			return f, i18n.Invalid("err.project.key", t.Key)
		}
		if found {
			return f, i18n.Conflict("err.conflict.project_exists", t.Key)
		}
		name := t.Key
		if strings.TrimSpace(t.Name) != "" {
			name = t.Name
		}
		if t.Name, err = CheckName(i18n.Key("err.w.project_name"), name, 80); err != nil {
			return f, err
		}
		if strings.TrimSpace(t.Prefix) == "" {
			if p, _ := FilePrefix(b); p != "" && !f.Taken[p] {
				t.Prefix = p
			}
		}
		if t.Prefix, err = pickPrefix(ctx, r, t.Key, &t.Prefix); err != nil {
			return f, err
		}
		if wid = t.WorkflowID; wid == 0 {
			if wid, err = r.DefaultWorkflowID(ctx); err != nil {
				return f, err
			}
		}
		t.WorkflowID = wid
	} else {
		if !found {
			return f, i18n.NotFound("err.nf.project", t.Key)
		}
		if d.Archived {
			return f, i18n.Invalid("err.import.archived", t.Key)
		}
		t.Name, t.Prefix = d.Name, d.Prefix
		if wid, found, err = r.ProjectWorkflowID(ctx, t.Key); err != nil {
			return f, err
		}
		if f.Next, err = r.NextNumber(ctx, t.Key); err != nil {
			return f, err
		}
		if f.Imported, err = r.Imported(ctx, t.Key); err != nil {
			return f, err
		}
		if f.Used, err = r.TakenNumbers(ctx, t.Key, t.Prefix); err != nil {
			return f, err
		}
		if slices.ContainsFunc(b.Items, func(it intake.Item) bool { return len(it.Versions) > 0 }) {
			if f.Versions, err = r.ImportVersions(ctx, t.Key); err != nil {
				return f, err
			}
		}
		if slices.ContainsFunc(b.Items, func(it intake.Item) bool { return len(it.Links) > 0 }) {
			if f.Blocks, err = r.BlockEdges(ctx); err != nil {
				return f, err
			}
		}
		t.WorkflowID = wid
	}
	f.Target = t
	if f.Workflow, err = LoadWorkflow(ctx, r, wid); err != nil {
		return f, err
	}
	if f.Users, err = r.Users(ctx); err != nil {
		return f, err
	}
	f.Labels, err = r.LabelNames(ctx)
	return f, err
}

// SuggestImportStatus — статус с тем же названием или ключом, иначе закрытый, если у записей с этим значением есть дата
// решения; пусто — выбирает человек.
func SuggestImportStatus(w *workflow.Workflow, value string, resolved bool) string {
	for _, s := range w.Statuses {
		if strings.EqualFold(s.Label, value) || strings.EqualFold(s.Key, value) {
			return s.Key
		}
	}
	if resolved {
		if s := w.FirstOf("done"); s != nil {
			return s.Key
		}
	}
	if value == "" {
		if s := w.InitialStatus(); s != nil {
			return s.Key
		}
	}
	return ""
}

// SuggestPerson — исполнитель по точному логину или отображаемому имени; имя на двоих — никто.
func SuggestPerson(users []*User, value string) string {
	found := ""
	for _, u := range users {
		if u.Disabled || (u.Username != value && u.Name != value && u.Author != value) {
			continue
		}
		if found != "" && found != u.Author {
			return ""
		}
		found = u.Author
	}
	return found
}

// ResolvedStatuses — значения статуса, хотя бы у одной записи которых есть дата решения.
func ResolvedStatuses(b *intake.Batch) map[string]bool {
	out := map[string]bool{}
	for _, it := range b.Items {
		if it.Resolved != nil {
			out[it.Status] = true
		}
	}
	return out
}

func estimateOf(spec ImportSpec, v string) (*int, error) {
	if v == "" {
		return nil, nil
	}
	s, ok := spec.Estimates[v]
	if !ok {
		s = intake.Estimate(v, PointScale)
	}
	if s == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(s)
	if err == nil {
		err = CheckPoints(n)
	} else {
		err = i18n.Invalid("err.import.estimate", s)
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// clip обрезает строку до max байт по границе символа.
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// labelKeys — метки записи, какими они будут на задаче.
type labelSet struct {
	byKey, byName map[string]string
	create        bool
	added         map[string]bool
}

// resolve — метки одной записи; что не перенесено, называется одной строкой на вид.
func (l *labelSet) resolve(raw []string, note func(kind, detail string)) []string {
	var out []string
	seen := map[string]bool{}
	dropped := map[string][]string{}
	for _, t := range NormTags(raw) {
		key, ok := l.byKey[t]
		if !ok {
			key, ok = l.byName[t]
		}
		if !ok {
			key = t
		}
		kind := ""
		switch {
		case seen[key]:
			continue
		case !ok && utf8.RuneCountInString(t) > maxImportLabelLen:
			kind = ImpLabelLong
		case !ok && !l.create:
			kind = ImpLabelSkipped
		case len(out) >= maxIssueLabels:
			kind = ImpLabelsPerIssue
		case !ok && !l.added[t] && len(l.added) >= maxNewLabels:
			kind = ImpLabelsPerFile
		}
		if kind != "" {
			dropped[kind] = append(dropped[kind], t)
			continue
		}
		if !ok {
			l.added[t] = true
		}
		seen[key] = true
		out = append(out, key)
	}
	for _, kind := range []string{ImpLabelLong, ImpLabelSkipped, ImpLabelsPerIssue, ImpLabelsPerFile} {
		if list := dropped[kind]; len(list) > 0 {
			note(kind, droppedNames(list))
		}
	}
	slices.Sort(out)
	return out
}

func droppedNames(list []string) string {
	const shown = 5
	var parts []string
	for _, t := range list[:min(len(list), shown)] {
		if r := []rune(t); len(r) > maxImportLabelLen {
			t = string(r[:maxImportLabelLen]) + "…"
		}
		parts = append(parts, t)
	}
	out := strings.Join(parts, ", ")
	if len(list) > shown {
		out += " (+" + strconv.Itoa(len(list)-shown) + ")"
	}
	return out
}

// PlanImport решает судьбу каждой записи. Ничего не пишет и не читает.
func PlanImport(f ImportFacts, b *intake.Batch, spec ImportSpec) (*ImportPlan, error) {
	w := f.Workflow
	p := &ImportPlan{Project: f.Target, WorkflowID: f.Target.WorkflowID, Source: b.Source, HasKey: b.HasKey,
		Issues: make([]ImportIssue, len(b.Items))}
	done := ResolvedStatuses(b)
	people := map[string]bool{"": true}
	for _, u := range f.Users {
		if !u.Disabled {
			people[u.Author] = true
		}
	}
	labels := &labelSet{byKey: map[string]string{}, byName: map[string]string{}, create: spec.CreateLabels, added: map[string]bool{}}
	for _, l := range f.Labels {
		labels.byKey[l.Key] = l.Key
		labels.byName[strings.ToLower(strings.TrimSpace(l.Name))] = l.Key
	}
	earlier := map[string]ImportedRec{}
	for _, r := range f.Imported {
		if r.Key != "" {
			earlier[r.Key] = r
		}
	}

	versions := map[string]ImportVersion{}
	for _, v := range f.Versions {
		versions[v.Name] = v
	}
	newVersions := map[string]bool{}
	source := ImportSourceName(b.Source)

	inFile := map[string]bool{}
	for i := range b.Items {
		it, out := &b.Items[i], &p.Issues[i]
		out.Row, out.OrigKey, out.OrigID, out.Parent = it.Row, it.Key, it.ID, -1
		note := func(kind, detail string) { p.Notes = append(p.Notes, ImportNote{kind, it.Row, it.Key, detail}) }
		if it.Key != "" {
			if r, ok := earlier[it.Key]; ok && !inFile[it.Key] {
				inFile[it.Key] = true
				out.Skip, out.Existing, out.Type = true, r.Task, r.Type
				out.Moved = r.Project != f.Target.Key
				note(ImpSkipImported, "")
				continue
			}
			if inFile[it.Key] {
				out.Failed = true
				note(ImpDuplicateKey, "")
				continue
			}
			inFile[it.Key] = true
		}
		title := strings.TrimSpace(strings.ReplaceAll(it.Title, "\ue000", ""))
		if title == "" {
			out.Failed = true
			note(ImpEmptyTitle, "")
			continue
		}
		desc := it.Desc
		if utf8.RuneCountInString(title) > MaxTitle {
			note(ImpTitleCut, "")
			if desc = intake.Neutralize(title); it.Desc != "" {
				desc += "\n\n" + it.Desc
			}
			title = strings.TrimSpace(string([]rune(title)[:MaxTitle]))
		}
		out.Title, out.Desc, out.Reporter = title, desc, clip(it.Reporter, 200)

		key, ok := spec.Statuses[it.Status]
		if !ok || key == "" {
			key = SuggestImportStatus(w, it.Status, done[it.Status])
		}
		st := w.Status(key)
		if st == nil {
			if key == "" {
				return nil, i18n.Invalid("err.import.status_unmapped", it.Status)
			}
			return nil, w.UnknownStatusErr(key)
		}
		out.Status, out.StatusLabel, out.Closed = st.Key, st.Label, workflow.IsClosed(st.Category)

		typ, ok := spec.Types[it.Type]
		if !ok || typ == "" {
			typ = intake.Type(it.Type)
		}
		var err error
		if out.Type, err = NormType(typ); err != nil {
			return nil, err
		}

		suggested, known := intake.Priority(it.Priority)
		prio, ok := spec.Priorities[it.Priority]
		if !ok || prio == "" {
			prio = suggested
		}
		if out.Priority, err = ParsePriority(prio); err != nil {
			return nil, err
		}
		if !known && out.Priority == 2 {
			note(ImpPriority, it.Priority)
		}

		if out.Points, err = estimateOf(spec, it.Estimate); err != nil {
			return nil, err
		}
		if it.Estimate != "" {
			n, err := strconv.ParseFloat(strings.ReplaceAll(it.Estimate, ",", "."), 64)
			if err != nil || out.Points == nil || math.Abs(n-float64(*out.Points)) > 1e-9 {
				to := "—"
				if out.Points != nil {
					to = strconv.Itoa(*out.Points)
				}
				note(ImpEstimate, it.Estimate+" → "+to)
			}
		}

		if it.Assignee != "" {
			who, ok := spec.People[it.Assignee]
			if !ok {
				who = SuggestPerson(f.Users, it.Assignee)
			}
			if !people[who] {
				return nil, i18n.Invalid("err.import.person", who)
			}
			if out.Assignee = who; who == "" {
				note(ImpPerson, it.Assignee)
			}
		}

		for _, v := range it.BadDates {
			note(ImpBadDate, v)
		}
		out.Due = it.Due
		dates(out, it, f.Now, note)
		raw := it.Labels
		if n := len(it.Sprints); n > 0 {
			if spec.SprintLabel {
				raw = append(slices.Clip(raw), it.Sprints[n-1])
			} else {
				p.SprintsLeft++
			}
		}
		out.Labels = labels.resolve(raw, note)
		setVersion(out, it, versions, newVersions, note)
		comments(out, it, source, f.Now, note)
		if n := len(it.Attached); n > 0 {
			out.Attached = n
			note(ImpAttachment, droppedNames(it.Attached))
		}
	}
	for v := range newVersions {
		p.NewVersions = append(p.NewVersions, v)
	}
	slices.Sort(p.NewVersions)
	for l := range labels.added {
		p.NewLabels = append(p.NewLabels, l)
	}
	slices.Sort(p.NewLabels)

	numberIssues(p, f, b, spec)
	placeParents(p, f, b)
	planLinks(p, f, b, spec)
	finishTexts(p, f)
	return p, nil
}

// setVersion — версия задачи: последняя из перечисленных, найденная по имени или новая; выпущенной задача не получает.
func setVersion(out *ImportIssue, it *intake.Item, have map[string]ImportVersion, added map[string]bool, note func(kind, detail string)) {
	var names []string
	seen := map[string]bool{}
	for _, v := range it.Versions {
		if v = strings.TrimSpace(v); v != "" && !seen[v] {
			seen[v] = true
			names = append(names, v)
		}
	}
	if len(names) == 0 {
		return
	}
	name, rest := names[len(names)-1], names[:len(names)-1]
	if len(rest) > 0 {
		note(ImpVersionExtra, droppedNames(rest))
	}
	if checked, err := CheckVersionName(name); err != nil {
		note(ImpVersionBad, droppedNames([]string{name}))
		return
	} else {
		name = checked
	}
	v, ok := have[name]
	switch {
	case ok && v.Released:
		note(ImpVersionDone, name)
		return
	case !ok && !added[name] && len(added) >= maxNewVersions:
		note(ImpVersionsMany, name)
		return
	case !ok:
		added[name] = true
	}
	out.Version, out.VersionID = name, v.ID
}

// finishTexts переводит ключи в текстах на те, что задачи получат на доске, и режет по пределу поля. Ключ, которого
// импорт не знает, а доска открыла бы как чужую задачу, разрывается.
func finishTexts(p *ImportPlan, f ImportFacts) {
	actual := map[string]string{}
	key := func(seq int64) string { return f.Target.Prefix + "-" + strconv.FormatInt(seq, 10) }
	for _, r := range f.Imported {
		if r.Key != "" && r.Project == f.Target.Key {
			actual[r.Key] = key(r.Seq)
		}
	}
	for i := range p.Issues {
		if it := &p.Issues[i]; !it.Skip && !it.Failed && it.OrigKey != "" {
			actual[it.OrigKey] = key(it.Seq)
		}
	}
	rewrite := func(k string) string {
		if v, ok := actual[k]; ok {
			return v
		}
		if prefix, _, _ := strings.Cut(k, "-"); prefix == f.Target.Prefix || f.Taken[prefix] {
			return intake.JoinKey(k)
		}
		return k
	}
	for i := range p.Issues {
		it := &p.Issues[i]
		if it.Skip || it.Failed {
			continue
		}
		cut := func(text, kind string) string {
			text = intake.RewriteKeys(text, rewrite)
			if len(text) > MaxText {
				p.Notes = append(p.Notes, ImportNote{kind, it.Row, it.OrigKey, ""})
				text = clip(text, MaxText)
			}
			return text
		}
		it.Desc = cut(it.Desc, ImpDescCut)
		for j := range it.Comments {
			it.Comments[j].Text = cut(it.Comments[j].Text, ImpCommentCut)
		}
	}
}

// dates переносит даты так, чтобы отчёты не ломались: будущее — момент импорта, решение не раньше создания,
// а без даты создания создана она тогда же, когда решена.
func dates(out *ImportIssue, it *intake.Item, now string, note func(kind, detail string)) {
	future := false
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		v := t.UTC().Format(TimeLayout)
		if v > now {
			future, v = true, ""
		}
		return v
	}
	created, updated, resolved := at(it.Created), at(it.Updated), at(it.Resolved)
	if future {
		note(ImpDateFuture, "")
	}
	if out.Closed {
		switch {
		case it.Resolved != nil:
			out.Done = resolved
		default:
			out.Done = updated // пусто — момент импорта
			if out.Done == "" {
				out.Done = created
			}
			note(ImpNoResolved, "")
		}
		if out.Done != "" && created != "" && out.Done < created {
			if it.Resolved != nil {
				note(ImpResolvedEarly, "")
			}
			out.Done = created
		}
	}
	if created == "" {
		created = out.Done
	}
	if updated == "" {
		updated = created
	}
	out.Created, out.Updated = created, updated
}

// numberIssues раздаёт номера и решает, какие исходные ключи станут прежними ключами задач.
func numberIssues(p *ImportPlan, f ImportFacts, b *intake.Batch, spec ImportSpec) {
	prefix, why := KeepNumbers(b, f.Target.Prefix, f.Next, KeptNumbers(f.Imported, f.Target.Key, f.Target.Prefix))
	p.FilePrefix = prefix
	p.KeepWhy, p.Keep = why, spec.KeepNumbers && why == ""
	p.PrefixTaken = prefix != "" && f.Taken[prefix]

	next := f.Next
	used := maps.Clone(f.Used)
	if used == nil {
		used = map[int64]bool{}
	}
	var rest []*ImportIssue // номера которых заняты или не сохраняются
	for i := range p.Issues {
		out := &p.Issues[i]
		if out.Skip || out.Failed {
			continue
		}
		if p.Keep {
			n, _ := strconv.ParseInt(reImportKey.FindStringSubmatch(out.OrigKey)[2], 10, 64)
			if !used[n] {
				out.Seq, used[n] = n, true
				next = max(next, n+1)
				continue
			}
		}
		rest = append(rest, out)
	}
	for _, out := range rest {
		out.Seq = next
		next++
		if p.Keep {
			p.Notes = append(p.Notes, ImportNote{ImpRenumbered, out.Row, out.OrigKey,
				f.Target.Prefix + "-" + strconv.FormatInt(out.Seq, 10)})
			continue
		}
		// Ключ с префиксом самого проекта стал бы спорить с его номерами — такой только показывается.
		m := reImportKey.FindStringSubmatch(out.OrigKey)
		out.KeyAlias = m != nil && m[1] != f.Target.Prefix && !f.Taken[m[1]]
	}
	p.NextNumber = next
}

// placeParents восстанавливает иерархию при любом порядке строк; чего правила типов не позволяют — без родителя.
func placeParents(p *ImportPlan, f ImportFacts, b *intake.Batch) {
	at := map[string]int{}
	for i := range p.Issues {
		if out := &p.Issues[i]; !out.Failed {
			if out.OrigKey != "" {
				at[out.OrigKey] = i
			}
			if out.OrigID != "" {
				at[strings.ToUpper(out.OrigID)] = i
			}
		}
	}
	earlier := map[string]ImportedRec{}
	for _, r := range f.Imported {
		if r.Project != f.Target.Key {
			continue
		}
		if r.Key != "" {
			earlier[r.Key] = r
		}
		// Числовые id разных источников друг о друге не знают.
		if r.ID != "" && r.Source == b.Source {
			earlier[strings.ToUpper(r.ID)] = r
		}
	}
	for i := range p.Issues {
		out, it := &p.Issues[i], &b.Items[i]
		if out.Skip || out.Failed || len(it.Parents) == 0 {
			continue
		}
		idx, task, typ, found, self := -1, int64(0), "", false, false
		for _, ref := range it.Parents {
			if j, ok := at[ref]; ok && j == i {
				self = true
				break
			} else if ok && !p.Issues[j].Moved {
				found, typ = true, p.Issues[j].Type
				if p.Issues[j].Skip {
					task = p.Issues[j].Existing
				} else {
					idx = j
				}
				break
			}
			if r, ok := earlier[ref]; ok {
				found, task, typ = true, r.Task, r.Type
				break
			}
		}
		kind := ""
		switch {
		case self:
			kind = ImpParentCycle
		case !found:
			kind = ImpParentMissing
		case out.Type == "epic":
			kind = ImpParentEpic
		case typ == "subtask":
			kind = ImpParentSub
		case out.Type == "subtask" && typ == "epic":
			kind = ImpParentSubEpic
		case idx >= 0 && reachesRow(p, idx, i):
			kind = ImpParentCycle
		}
		if kind != "" {
			p.Notes = append(p.Notes, ImportNote{kind, out.Row, out.OrigKey, it.Parents[0]})
			continue
		}
		out.Parent, out.ParentTask = idx, task
	}
}

// reachesRow — ведёт ли цепочка родителей от from к to.
func reachesRow(p *ImportPlan, from, to int) bool {
	for steps := 0; from >= 0 && steps <= len(p.Issues); steps++ {
		if from == to {
			return true
		}
		from = p.Issues[from].Parent
	}
	return false
}
