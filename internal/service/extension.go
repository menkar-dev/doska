package service

import (
	"context"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luarule"
)

const extensionErrorsShown = 20

// ExtensionService installs extensions and keeps the registry of their rules as the database says.
type ExtensionService struct {
	repo     issue.ExtensionReads
	units    issue.ExtensionUnits
	stamp    func() string
	registry *extension.Registry

	installing sync.Mutex // the check for a taken version and its write go together

	mu       sync.Mutex
	disabled bool // by the start flag
	rev      int64
	compiled map[int64]*extension.Rule // by version
}

func NewExtensionService(repo issue.ExtensionReads, units issue.ExtensionUnits, stamp func() string) *ExtensionService {
	s := &ExtensionService{repo: repo, units: units, stamp: stamp, registry: &extension.Registry{}, compiled: map[int64]*extension.Rule{}}
	s.registry.Persist = s.persist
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
	var rules []*extension.Rule
	compiled := map[int64]*extension.Rule{}
	for _, e := range rows {
		if e.Disabled != "" || len(e.Uses) == 0 {
			continue
		}
		rule := s.compiled[e.Current]
		if rule == nil {
			v, err := s.repo.ExtensionVersion(ctx, e.Current)
			if err != nil {
				return err
			}
			if prog, err := compilePackage(v.Package); err != nil {
				// not cached: tried again after the next change of the packages
				log.Printf("extension %s: %v", e.ID, err)
				rule = &extension.Rule{Program: extension.Broken(err)}
			} else {
				rule = &extension.Rule{Program: prog}
				compiled[e.Current] = rule
			}
		} else {
			compiled[e.Current] = rule
		}
		projects := map[string]bool{}
		for _, u := range e.Uses {
			projects[u.Project] = u.Strict
		}
		rules = append(rules, &extension.Rule{Version: e.Current, ID: e.ID, Name: e.Name, Program: rule.Program, Fails: e.Fails, Projects: projects})
	}
	s.compiled, s.rev = compiled, rev
	s.registry.Set(rules)
	return nil
}

func compilePackage(data []byte) (*luarule.Program, error) {
	p, err := extension.Read(data)
	if err != nil {
		return nil, err
	}
	return p.Compile()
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
	return out, nil
}

func (s *ExtensionService) Get(ctx context.Context, id string) (*ExtensionDetailDTO, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	e, err := s.find(ctx, id)
	if err != nil {
		return nil, err
	}
	d := &ExtensionDetailDTO{ExtensionDTO: extensionDTO(ctx, e)}
	versions, err := s.repo.ExtensionVersions(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, v := range versions {
		d.Versions = append(d.Versions, ExtensionVersionDTO{Seq: v.Seq, Version: v.Version, InstalledAt: v.InstalledAt, InstalledBy: v.InstalledBy, Current: v.Seq == e.Current})
	}
	if d.Errors, err = s.failures(ctx, id, extensionErrorsShown); err != nil {
		return nil, err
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
	if _, err := p.Compile(); err != nil {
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
			Author: p.Author, Description: p.Description, Package: data, InstalledAt: s.stamp(), InstalledBy: author}); err != nil {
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

// sameFiles compares the code, not the archive: the same files packed again are the same package.
func sameFiles(a, b []extension.File) bool {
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
	e, err := s.find(ctx, id)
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
func (s *ExtensionService) Use(ctx context.Context, id string, seq int64) error {
	versions, err := s.repo.ExtensionVersions(ctx, id)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(versions, func(v issue.ExtensionVersion) bool { return v.Seq == seq })
	return s.change(ctx, id, func(tx issue.ExtensionTx, e *issue.ExtensionRow) (i18n.M, error) {
		if i < 0 {
			return i18n.M{}, i18n.NotFound("err.ext.no_version", id)
		}
		return issue.Ev("au.ext_version", e.Name, versions[i].Version), tx.SetExtensionCurrent(ctx, id, seq)
	})
}

// Switch turns an extension off or on for the whole board; turning it on forgets the errors.
func (s *ExtensionService) Switch(ctx context.Context, id string, on bool) error {
	return s.change(ctx, id, func(tx issue.ExtensionTx, e *issue.ExtensionRow) (i18n.M, error) {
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

// ForProject lists the switches of one project.
func (s *ExtensionService) ForProject(ctx context.Context, project string) ([]ProjectExtensionDTO, error) {
	if err := issue.WriterOf(ctx).Require(PermAdminister, project); err != nil {
		return nil, err
	}
	rows, err := s.repo.Extensions(ctx)
	if err != nil {
		return nil, err
	}
	out := []ProjectExtensionDTO{}
	for _, e := range rows {
		d := ProjectExtensionDTO{ID: e.ID, Name: e.Name, Description: e.Description, State: extensionState(e.Disabled)}
		for _, u := range e.Uses {
			if u.Project == project {
				d.On, d.Strict = true, u.Strict
			}
		}
		out = append(out, d)
	}
	slices.SortStableFunc(out, func(a, b ProjectExtensionDTO) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// SetForProject is all a project administrator decides: on or off, and whether a broken rule refuses.
func (s *ExtensionService) SetForProject(ctx context.Context, project, id string, on, strict bool) error {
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
	strict = strict && on
	if was == on && wasStrict == strict {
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
		if err := tx.SetExtensionUse(ctx, id, project, on, strict); err != nil {
			return err
		}
		return tx.Audit(ctx, author, issue.ProjectSubject(project), issue.Ev(key, e.Name, project))
	})
	if err != nil {
		return err
	}
	s.reload(ctx)
	return nil
}
