package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

const extensionErrorsShown = 20

type compiledRule struct {
	program  extension.Program // nil when the tables answer without it
	rules    extension.Rules
	settings []extension.Setting
}

type projectExtension struct{ id, project string }

// ExtensionService installs extensions and keeps the registry of their rules as the database says.
type ExtensionService struct {
	repo     issue.ExtensionReads
	units    issue.ExtensionUnits
	statuses statusList
	labels   labelList
	types    func(context.Context) (issue.Types, error)
	bench    bench
	stamp    func() string
	registry *extension.Registry
	answers  answerLog
	trials   issue.ExtensionTrials
	resolve  func(ctx context.Context, ref string) (int64, error) // of what the caller sees

	installing sync.Mutex // the check for a taken version and its write go together

	mu       sync.Mutex
	disabled bool // by the start flag
	rev      int64
	compiled map[int64]compiledRule // by version
}

func NewExtensionService(repo issue.ExtensionReads, units issue.ExtensionUnits, statuses statusList, labels labelList, stamp func() string,
	types func(context.Context) (issue.Types, error)) *ExtensionService {
	s := &ExtensionService{repo: repo, units: units, statuses: statuses, labels: labels, stamp: stamp, types: types, registry: &extension.Registry{}, compiled: map[int64]compiledRule{}}
	s.registry.Persist = s.persist
	s.answers.stamp = stamp
	return s
}

// Rules is what the writes of the board ask.
func (s *ExtensionService) Rules() issue.RuleSource { return s.registry }

func (s *ExtensionService) AllOff() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.disabled
}

// Load compiles what is on. It is never called inside a write.
func (s *ExtensionService) Load(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.disabled {
		return nil
	}
	rev, err := s.repo.ExtensionRev(ctx)
	if err != nil {
		return err
	}
	rows, err := s.repo.Extensions(ctx)
	if err != nil {
		return err
	}
	stored, err := s.stored(ctx)
	if err != nil {
		return err
	}
	var rules []*extension.Rule
	compiled := map[int64]compiledRule{}
	for _, e := range rows {
		if e.Disabled != "" || len(e.Uses) == 0 {
			continue
		}
		c, ok := s.compiled[e.Current]
		if !ok {
			v, err := s.repo.ExtensionVersion(ctx, e.Current)
			if err != nil {
				return err
			}
			if c, err = compilePackage(v); err != nil {
				// not cached: tried again after the next change of the packages
				log.Printf("extension %s: %v", e.ID, err)
				c.program = extension.Broken(err)
				if c.rules, ok = extension.ReadStored(v.Checks); !ok {
					c.rules.Status = true
				}
			} else {
				compiled[e.Current] = c
			}
		} else {
			compiled[e.Current] = c
		}
		rule := &extension.Rule{Version: e.Current, ID: e.ID, Name: e.Name, Rules: c.rules, Program: c.program, Fails: e.Fails,
			Projects: map[string]bool{}, Settings: map[string]map[string]any{}, Missing: map[string]string{}}
		for _, u := range e.Uses {
			rule.Projects[u.Project] = u.Strict
			rule.Settings[u.Project], rule.Missing[u.Project] = extension.Effective(c.settings, stored[projectExtension{e.ID, u.Project}])
		}
		rules = append(rules, rule)
	}
	s.compiled, s.rev = compiled, rev
	s.registry.Set(rules)
	return nil
}

// typeKeys are the issue types a check of a new package may name; none on a failure, the standard ones still hold.
func (s *ExtensionService) typeKeys(ctx context.Context) []string {
	types, err := s.types(ctx)
	if err != nil {
		log.Printf("extensions: issue types: %v", err)
	}
	return types.Keys()
}

// compilePackage does not run the code of a package that has only tables.
func compilePackage(v *issue.ExtensionVersion) (c compiledRule, err error) {
	p, err := extension.Read(v.Package)
	if err != nil {
		return c, err
	}
	c.settings = p.Settings
	if rules, ok := extension.ReadStored(v.Checks); ok && !rules.NeedsScript() {
		c.rules = rules
		return c, nil
	}
	p.AnyTypes = true
	prog, err := p.Compile()
	if err != nil {
		return c, err
	}
	c.program, c.rules = prog, p.Rules
	return c, nil
}

// stored are the values filled in, decoded.
func (s *ExtensionService) stored(ctx context.Context) (map[projectExtension]map[string]any, error) {
	rows, err := s.repo.ExtensionSettings(ctx)
	if err != nil {
		return nil, err
	}
	out := map[projectExtension]map[string]any{}
	for _, v := range rows {
		var x any
		if err := json.Unmarshal([]byte(v.Value), &x); err != nil {
			continue
		}
		at := projectExtension{v.Extension, v.Project}
		if out[at] == nil {
			out[at] = map[string]any{}
		}
		out[at][v.Key] = x
	}
	return out, nil
}

// settingsOf the version in use; none when its package cannot be read.
func (s *ExtensionService) settingsOf(ctx context.Context, e *issue.ExtensionRow) ([]extension.Setting, error) {
	settings, _, err := s.inUse(ctx, e)
	return settings, err
}

func (s *ExtensionService) inUse(ctx context.Context, e *issue.ExtensionRow) ([]extension.Setting, extension.Rules, error) {
	v, err := s.repo.ExtensionVersion(ctx, e.Current)
	if err != nil {
		return nil, extension.Rules{}, err
	}
	p, err := extension.Read(v.Package)
	if err != nil {
		return nil, extension.Rules{}, nil
	}
	// a version installed before the tables were kept has the one rule there was
	rules, ok := extension.ReadStored(v.Checks)
	if !ok {
		rules.Status = true
	}
	return p.Settings, rules, nil
}

// Watch reads the packages again when another process of the board has changed them.
func (s *ExtensionService) Watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		rev, err := s.repo.ExtensionRev(ctx)
		if err != nil {
			continue
		}
		s.mu.Lock()
		same := rev == s.rev
		s.mu.Unlock()
		if !same {
			if err := s.Load(ctx); err != nil {
				log.Printf("extensions: %v", err)
			}
		}
	}
}

func (s *ExtensionService) reload(ctx context.Context) {
	if err := s.Load(context.WithoutCancel(ctx)); err != nil {
		log.Printf("extensions: %v", err)
	}
}

// persist stores what a write met, in a write of its own.
func (s *ExtensionService) persist(ctx context.Context, r issue.RuleReport) {
	author := ""
	if p := issue.WriterOf(ctx); p != nil {
		author = p.Name
	}
	// not the request's context: its guards belong to the change that is over
	ctx = context.Background()
	rows, err := s.repo.Extensions(ctx)
	if err != nil {
		log.Printf("extensions: %v", err)
		return
	}
	earlier := map[string][]issue.ExtensionFailure{}
	for id, st := range r.States {
		if st.TurnedOff {
			if earlier[id], err = s.repo.ExtensionErrors(ctx, id, extensionErrorsShown); err != nil {
				log.Printf("extensions: %v", err)
			}
		}
	}
	err = issue.StoreRuleReport(ctx, s.units, issue.RuleReportIn{RuleReport: r, Extensions: rows, Earlier: earlier,
		Author: author, Stamp: s.stamp, Limit: extension.MaxFails})
	if err != nil {
		log.Printf("extensions: %v", err)
	}
}

func extensionSubject(id string) string { return "extension:" + id }

// isPerson: a signed-in human, not an agent by its own token or session, nor the shared token.
func isPerson(ctx context.Context) bool {
	a := ActorOf(ctx)
	return issue.PrincipalOf(ctx) != nil && (a.Via == ViaUI || a.Via == ViaREST) && issue.AgentSessionOf(ctx) == 0
}

// Code on the server is changed by a person who administers the board, not by an agent or a shared token.
func requireInstaller(ctx context.Context) error {
	if !CanManageTokens(ctx) {
		return i18n.Forbidden("err.ext.person")
	}
	return nil
}

func (s *ExtensionService) find(ctx context.Context, id string) (*issue.ExtensionRow, error) {
	rows, err := s.repo.Extensions(ctx)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(rows, func(e *issue.ExtensionRow) bool { return e.ID == id }); i >= 0 {
		return rows[i], nil
	}
	return nil, i18n.NotFound("err.ext.not_found", id)
}

// findAny also knows what was saved and never installed.
func (s *ExtensionService) findAny(ctx context.Context, id string) (*issue.ExtensionRow, error) {
	e, err := s.find(ctx, id)
	if err == nil || !errors.Is(err, i18n.ErrNotFound) {
		return e, err
	}
	rows, err2 := s.repo.ExtensionDrafts(ctx)
	if err2 != nil {
		return nil, err2
	}
	if i := slices.IndexFunc(rows, func(e *issue.ExtensionRow) bool { return e.ID == id }); i >= 0 {
		return rows[i], nil
	}
	return nil, err
}

func (s *ExtensionService) usedIn(ctx context.Context, project string) (bool, error) {
	rows, err := s.repo.Extensions(ctx)
	return slices.ContainsFunc(rows, func(e *issue.ExtensionRow) bool {
		return slices.ContainsFunc(e.Uses, func(u issue.ExtensionUse) bool { return u.Project == project })
	}), err
}

func extensionState(disabled string) string {
	switch disabled {
	case issue.ExtOff:
		return "off"
	case issue.ExtTurnedOff:
		return "errors"
	}
	return "on"
}

func extensionDTO(ctx context.Context, e *issue.ExtensionRow) ExtensionDTO {
	d := ExtensionDTO{ID: e.ID, Name: e.Name, Version: e.Version, Author: e.Author, Description: e.Description,
		State: extensionState(e.Disabled), Projects: []ExtensionUseDTO{}}
	if e.Current == 0 {
		d.State = "draft"
	}
	for _, u := range e.Uses {
		d.Projects = append(d.Projects, ExtensionUseDTO{Project: u.Project, Name: u.Name, Color: u.Color, Strict: u.Strict})
	}
	return d
}

func (s *ExtensionService) failures(ctx context.Context, id string, limit int) ([]ExtensionErrorDTO, error) {
	list, err := s.repo.ExtensionErrors(ctx, id, limit)
	if err != nil {
		return nil, err
	}
	lang := i18n.LangOfCtx(ctx)
	out := []ExtensionErrorDTO{}
	for _, f := range list {
		out = append(out, ExtensionErrorDTO{At: f.At, Issue: f.Key, Text: f.Reason.Text(lang)})
	}
	return out, nil
}

// needs are the projects where these settings leave a required one empty.
func (s *ExtensionService) needs(ctx context.Context, e *issue.ExtensionRow, settings []extension.Setting) (NeedsSettingsDTO, error) {
	var out NeedsSettingsDTO
	stored, err := s.stored(ctx)
	if err != nil {
		return out, err
	}
	for _, u := range e.Uses {
		if _, missing := extension.Effective(settings, stored[projectExtension{e.ID, u.Project}]); missing == "" {
			continue
		}
		if issue.CanSee(ctx, u.Project) {
			out.Needs = append(out.Needs, ExtensionUseDTO{Project: u.Project, Name: u.Name, Color: u.Color, Strict: u.Strict})
		} else {
			out.Hidden++
		}
	}
	return out, nil
}

// List is the page of the board's administrator.
func (s *ExtensionService) List(ctx context.Context) ([]ExtensionDTO, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	rows, err := s.repo.Extensions(ctx)
	if err != nil {
		return nil, err
	}
	out := []ExtensionDTO{}
	for _, e := range rows {
		d := extensionDTO(ctx, e)
		settings, err := s.settingsOf(ctx, e)
		if err != nil {
			return nil, err
		}
		if d.NeedsSettingsDTO, err = s.needs(ctx, e, settings); err != nil {
			return nil, err
		}
		if e.Disabled == issue.ExtTurnedOff {
			last, err := s.failures(ctx, e.ID, 1)
			if err != nil {
				return nil, err
			}
			if len(last) > 0 {
				d.Last = &last[0]
			}
		}
		out = append(out, d)
	}
	if !CanManageTokens(ctx) {
		return out, nil
	}
	drafts, err := s.repo.ExtensionDrafts(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range drafts {
		out = append(out, extensionDTO(ctx, e))
	}
	return out, nil
}

// Get gives who does not install the version in use only, and who does not administer the board nothing of where it is
// on and what failed there.
func (s *ExtensionService) Get(ctx context.Context, id string) (*ExtensionDetailDTO, error) {
	e, err := s.readable(ctx, id)
	if err != nil {
		return nil, err
	}
	d := &ExtensionDetailDTO{ExtensionDTO: extensionDTO(ctx, e)}
	versions, err := s.versionsFor(ctx, e)
	if err != nil {
		return nil, err
	}
	for _, v := range versions {
		d.Versions = append(d.Versions, ExtensionVersionDTO{Seq: v.Seq, Version: v.Version, InstalledAt: v.InstalledAt, InstalledBy: v.InstalledBy, Current: v.Seq == e.Current, Newer: v.Seq > e.Current})
	}
	d.All = IsAdmin(ctx)
	if !d.All {
		d.Projects = []ExtensionUseDTO{}
	}
	if e.Current == 0 {
		if len(versions) > 0 {
			d.Files, d.Unreadable, err = s.files(ctx, versions[0].Seq)
		}
		return d, err
	}
	if d.All {
		if d.Errors, err = s.failures(ctx, id, extensionErrorsShown); err != nil {
			return nil, err
		}
		// a list for reading only: the page has the buttons to turn the rule off
		if d.Answers, err = s.latest(ctx, id); err != nil {
			log.Printf("answers of extension %s: %v", id, err)
		}
	}
	cur, err := s.repo.ExtensionVersion(ctx, e.Current)
	if err != nil {
		return nil, err
	}
	// the page has the only buttons to turn it off, go back and remove, so it opens in any case
	p, err := extension.Read(cur.Package)
	if err != nil {
		d.Unreadable = i18n.ErrText(i18n.LangOfCtx(ctx), err)
		return d, nil
	}
	if d.All {
		if d.NeedsSettingsDTO, err = s.needs(ctx, e, p.Settings); err != nil {
			return nil, err
		}
	}
	for _, f := range p.Files {
		d.Files = append(d.Files, ExtensionFileDTO{f.Name, f.Text})
	}
	return d, nil
}

// Install checks a package and, unless preview, makes it the version in use.
func (s *ExtensionService) Install(ctx context.Context, data []byte, preview bool) (*ExtensionPreviewDTO, error) {
	if err := requireInstaller(ctx); err != nil {
		return nil, err
	}
	// compiling runs the code, and the start flag says no code runs
	if s.AllOff() {
		return nil, i18n.Invalid("err.ext.all_off")
	}
	p, err := extension.Read(data)
	if err != nil {
		return nil, err
	}
	p.Types = s.typeKeys(ctx)
	if _, err := p.Verify(); err != nil {
		return nil, err
	}
	s.installing.Lock()
	defer s.installing.Unlock()
	out := &ExtensionPreviewDTO{ID: p.ID, Name: p.Name, Version: p.Version, Author: p.Author, Description: p.Description}
	versions, err := s.repo.ExtensionVersions(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var same int64 // the very same package, installed before
	current := int64(0)
	if e, err := s.find(ctx, p.ID); err == nil {
		out.Installed, current = e.Version, e.Current
		if out.NeedsSettingsDTO, err = s.needs(ctx, e, p.Settings); err != nil {
			return nil, err
		}
	}
	for _, v := range versions {
		if v.Version != p.Version {
			continue
		}
		old, err := s.repo.ExtensionVersion(ctx, v.Seq)
		if err != nil {
			return nil, err
		}
		was, err := extension.Read(old.Package)
		if err != nil {
			return nil, err
		}
		if !sameFiles(was.Files, p.Files) {
			return nil, i18n.Invalid("err.ext.version_taken", p.Version)
		}
		same = v.Seq
	}
	if preview || (same != 0 && same == current) {
		return out, nil
	}
	author := issue.AuditWho(ctx)
	err = s.units.Write(ctx, func(tx issue.ExtensionTx) error {
		if same != 0 {
			if err := tx.SetExtensionCurrent(ctx, p.ID, same); err != nil {
				return err
			}
		} else if _, err := tx.AddExtensionVersion(ctx, issue.ExtensionVersion{Extension: p.ID, Version: p.Version, Name: p.Name,
			Author: p.Author, Description: p.Description, Package: data, Checks: p.Rules.Stored(), InstalledAt: s.stamp(), InstalledBy: author}); err != nil {
			return err
		}
		key := "au.ext_installed"
		if out.Installed != "" {
			key = "au.ext_updated"
		}
		return tx.Audit(ctx, author, extensionSubject(p.ID), issue.Ev(key, p.Name, p.Version))
	})
	if err != nil {
		return nil, err
	}
	s.reload(ctx)
	return out, nil
}

// sameFiles compares the code, not the archive: the same files packed again are the same package, with its tests or
// without them.
func sameFiles(a, b []extension.File) bool {
	code := func(f []extension.File) []extension.File {
		return slices.DeleteFunc(slices.Clone(f), func(f extension.File) bool { return extension.IsTest(f.Name) })
	}
	return sameAll(code(a), code(b))
}

func sameAll(a, b []extension.File) bool {
	sorted := func(f []extension.File) []extension.File {
		return slices.SortedFunc(slices.Values(f), func(x, y extension.File) int { return strings.Compare(x.Name, y.Name) })
	}
	return slices.Equal(sorted(a), sorted(b))
}

// change runs one board-level change of an installed extension with its audit line.
func (s *ExtensionService) change(ctx context.Context, id string, fn func(issue.ExtensionTx, *issue.ExtensionRow) (i18n.M, error)) error {
	if err := requireInstaller(ctx); err != nil {
		return err
	}
	e, err := s.findAny(ctx, id)
	if err != nil {
		return err
	}
	author := issue.AuditWho(ctx)
	err = s.units.Write(ctx, func(tx issue.ExtensionTx) error {
		ev, err := fn(tx, e)
		if err != nil {
			return err
		}
		return tx.Audit(ctx, author, extensionSubject(id), ev)
	})
	if err != nil {
		return err
	}
	s.reload(ctx)
	return nil
}

// Use goes back, or forward, to an installed version.
func (s *ExtensionService) Use(ctx context.Context, id string, seq int64) (NeedsSettingsDTO, error) {
	var none NeedsSettingsDTO
	versions, err := s.repo.ExtensionVersions(ctx, id)
	if err != nil {
		return none, err
	}
	i := slices.IndexFunc(versions, func(v issue.ExtensionVersion) bool { return v.Seq == seq })
	err = s.change(ctx, id, func(tx issue.ExtensionTx, e *issue.ExtensionRow) (i18n.M, error) {
		if i < 0 {
			return i18n.M{}, i18n.NotFound("err.ext.no_version", id)
		}
		return issue.Ev("au.ext_version", e.Name, versions[i].Version), tx.SetExtensionCurrent(ctx, id, seq)
	})
	if err != nil {
		return none, err
	}
	e, err := s.find(ctx, id)
	if err != nil {
		return none, err
	}
	settings, err := s.settingsOf(ctx, e)
	if err != nil {
		return none, err
	}
	return s.needs(ctx, e, settings)
}

// Switch turns an extension off or on for the whole board; turning it on forgets the errors.
func (s *ExtensionService) Switch(ctx context.Context, id string, on bool) error {
	return s.change(ctx, id, func(tx issue.ExtensionTx, e *issue.ExtensionRow) (i18n.M, error) {
		if e.Current == 0 {
			return i18n.M{}, i18n.NotFound("err.ext.not_found", id)
		}
		if on {
			return issue.Ev("au.ext_on", e.Name), tx.SetExtensionState(ctx, id, "", 0)
		}
		return issue.Ev("au.ext_off", e.Name), tx.SetExtensionState(ctx, id, issue.ExtOff, e.Fails)
	})
}

func (s *ExtensionService) Remove(ctx context.Context, id string) error {
	return s.change(ctx, id, func(tx issue.ExtensionTx, e *issue.ExtensionRow) (i18n.M, error) {
		return issue.Ev("au.ext_removed", e.Name), tx.RemoveExtension(ctx, id)
	})
}

// ForProject lists the switches of one project, with the settings of each.
func (s *ExtensionService) ForProject(ctx context.Context, project string) ([]ProjectExtensionDTO, error) {
	if err := issue.WriterOf(ctx).Require(PermAdminister, project); err != nil {
		return nil, err
	}
	rows, err := s.repo.Extensions(ctx)
	if err != nil {
		return nil, err
	}
	stored, err := s.stored(ctx)
	if err != nil {
		return nil, err
	}
	w, err := s.statuses.ProjectModel(ctx, project)
	if err != nil {
		return nil, err
	}
	lang := i18n.LangOfCtx(ctx)
	out := []ProjectExtensionDTO{}
	for _, e := range rows {
		d := ProjectExtensionDTO{ID: e.ID, Name: e.Name, Description: e.Description, State: extensionState(e.Disabled)}
		for _, u := range e.Uses {
			if u.Project == project {
				d.On, d.Strict = true, u.Strict
			}
		}
		settings, rules, err := s.inUse(ctx, e)
		if err != nil {
			return nil, err
		}
		values := stored[projectExtension{e.ID, project}]
		for _, x := range settings {
			one := ProjectSettingDTO{Key: x.Key, Title: x.Title.In(lang), Type: x.Type, Options: x.Options,
				Default: x.Default, Required: x.Required}
			if v, ok := x.Value(values[x.Key]); ok {
				one.Value = v
			}
			d.Settings = append(d.Settings, one)
		}
		d.Rules = projectRules(e.ID, rules, extension.Speaker{Lang: lang, Workflow: w, Settings: settings}, values)
		out = append(out, d)
	}
	slices.SortStableFunc(out, func(a, b ProjectExtensionDTO) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

func projectRules(id string, rules extension.Rules, say extension.Speaker, stored map[string]any) []ProjectRuleDTO {
	say.Values, _ = extension.Effective(say.Settings, stored)
	var out []ProjectRuleDTO
	if rules.Status {
		out = append(out, ProjectRuleDTO{When: say.Script().When, Then: say.Script().Then})
	}
	for _, c := range rules.Checks {
		x := say.Say(c)
		out = append(out, ProjectRuleDTO{Name: x.Name, Rule: c.Rule(id), When: x.When, Then: x.Then})
	}
	return out
}

type settingChange struct {
	key, json, shown string // json "" goes back to the default
}

// settingChanges checks what was sent against the manifest and returns what differs from the stored values, which it
// updates to what they will be.
func settingChanges(settings []extension.Setting, stored, given map[string]any) ([]settingChange, error) {
	var out []settingChange
	for _, k := range slices.Sorted(maps.Keys(given)) {
		i := slices.IndexFunc(settings, func(x extension.Setting) bool { return x.Key == k })
		if i < 0 {
			return nil, i18n.Invalid("err.ext.setting_unknown", shortText(k, 40))
		}
		x := settings[i]
		was, had := x.Value(stored[k])
		if given[k] == nil || given[k] == "" {
			if _, there := stored[k]; there {
				delete(stored, k)
				out = append(out, settingChange{key: k})
			}
			continue
		}
		v, ok := x.Value(given[k])
		if !ok {
			return nil, i18n.Invalid("err.ext.setting_value", k, x.Type)
		}
		if had && was == v {
			continue
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		stored[k] = v
		out = append(out, settingChange{k, string(raw), shortText(extension.Display(v), 100)})
	}
	return out, nil
}

func shortText(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// SetForProject is all a project administrator decides: on or off, whether a broken rule refuses, and the settings.
// What is nil or left out of given stays; nil or "" in given goes back to the default.
func (s *ExtensionService) SetForProject(ctx context.Context, project, id string, newOn, newStrict *bool, given map[string]any) error {
	if err := issue.WriterOf(ctx).Require(PermAdminister, project); err != nil {
		return err
	}
	// a rule is not switched off by whom it restrains
	if !isPerson(ctx) {
		return i18n.Forbidden("err.ext.project_person")
	}
	e, err := s.find(ctx, id)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(e.Uses, func(u issue.ExtensionUse) bool { return u.Project == project })
	was, wasStrict := i >= 0, i >= 0 && e.Uses[i].Strict
	on, strict := was, wasStrict
	if newOn != nil {
		on = *newOn
	}
	if newStrict != nil {
		strict = *newStrict
	}
	strict = strict && on
	settings, err := s.settingsOf(ctx, e)
	if err != nil {
		return err
	}
	all, err := s.stored(ctx)
	if err != nil {
		return err
	}
	values := all[projectExtension{id, project}]
	if values == nil {
		values = map[string]any{}
	}
	changes, err := settingChanges(settings, values, given)
	if err != nil {
		return err
	}
	// an extension that is on already stays switchable when a new version asks for more
	if on && (!was || len(changes) > 0) {
		if _, missing := extension.Effective(settings, values); missing != "" {
			i := slices.IndexFunc(settings, func(x extension.Setting) bool { return x.Key == missing })
			return i18n.Invalid("err.ext.setting_required", settings[i].Title.In(i18n.LangOfCtx(ctx)))
		}
	}
	switched := was != on || wasStrict != strict
	if !switched && len(changes) == 0 {
		return nil
	}
	key := "au.ext_project_off"
	switch {
	case on && strict:
		key = "au.ext_project_strict"
	case on:
		key = "au.ext_project_on"
	}
	author := issue.AuditWho(ctx)
	err = s.units.Write(ctx, func(tx issue.ExtensionTx) error {
		if err := issue.NewScope(tx).ProjectWritable(ctx, project); err != nil {
			return err
		}
		if switched {
			if err := tx.SetExtensionUse(ctx, id, project, on, strict); err != nil {
				return err
			}
			if err := tx.Audit(ctx, author, issue.ProjectSubject(project), issue.Ev(key, e.Name, project)); err != nil {
				return err
			}
		}
		for _, c := range changes {
			if err := tx.SetExtensionSetting(ctx, id, project, c.key, c.json); err != nil {
				return err
			}
			ev := issue.Ev("au.ext_setting", e.Name, project, c.key, c.shown)
			if c.json == "" {
				ev = issue.Ev("au.ext_setting_reset", e.Name, project, c.key)
			}
			if err := tx.Audit(ctx, author, issue.ProjectSubject(project), ev); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.reload(ctx)
	return nil
}
