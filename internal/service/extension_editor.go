package service

import (
	"context"
	"errors"
	"log"
	"runtime/debug"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/extdev"
	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/workflow"
)

type statusList interface {
	AllStatuses(ctx context.Context) ([]StatusInfo, error)
	ProjectModel(ctx context.Context, project string) (*workflow.Workflow, error)
}

type labelList interface {
	List(ctx context.Context) ([]*LabelDTO, error)
}

const (
	checkTime = 3 * time.Second
	testsTime = 5 * time.Second
	benchMax  = 2 // checks and runs of tests at once, of everybody: the rules of live writes need the processor too
)

// bench runs the code of the editor, one piece at a time for a person. What does not end in time keeps its place until
// it does, so a hanging script cannot be started again and again.
type bench struct {
	mu   sync.Mutex
	busy map[string]bool
}

func onBench[T any](b *bench, who string, limit time.Duration, run func(context.Context) T) (T, error) {
	var none T
	b.mu.Lock()
	if b.busy[who] || len(b.busy) >= benchMax {
		b.mu.Unlock()
		return none, i18n.Conflict("err.ext.editor_busy")
	}
	if b.busy == nil {
		b.busy = map[string]bool{}
	}
	b.busy[who] = true
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	type end struct {
		v   T
		err error
	}
	done := make(chan end, 1)
	go func() {
		defer cancel()
		defer func() {
			b.mu.Lock()
			delete(b.busy, who)
			b.mu.Unlock()
		}()
		var e end
		defer func() {
			if p := recover(); p != nil {
				log.Printf("extension editor: %v\n%s", p, debug.Stack())
				e.err = i18n.Invalid("err.ext.editor_broke")
			}
			done <- e
		}()
		e.v = run(ctx)
	}()
	// a little longer than ctx, for the case that is running to end by its own limit
	timer := time.NewTimer(limit + time.Second)
	defer timer.Stop()
	select {
	case e := <-done:
		return e.v, e.err
	case <-timer.C:
		return none, i18n.Invalid("err.ext.editor_time", int(limit/time.Second))
	}
}

// readable: who installs reads everything, who may administer a project the version in use.
func (s *ExtensionService) readable(ctx context.Context, id string) (*issue.ExtensionRow, error) {
	if CanManageTokens(ctx) {
		return s.findAny(ctx, id)
	}
	if err := requireReader(ctx); err != nil {
		return nil, err
	}
	return s.find(ctx, id)
}

func requireReader(ctx context.Context) error {
	if p := issue.WriterOf(ctx); p != nil && p.Anywhere(PermAdminister) {
		return nil
	}
	return RequireAdmin(ctx)
}

// versionsFor leaves out what the reader may not read.
func (s *ExtensionService) versionsFor(ctx context.Context, e *issue.ExtensionRow) ([]issue.ExtensionVersion, error) {
	versions, err := s.repo.ExtensionVersions(ctx, e.ID)
	if err != nil || CanManageTokens(ctx) {
		return versions, err
	}
	return slices.DeleteFunc(versions, func(v issue.ExtensionVersion) bool { return v.Seq != e.Current }), nil
}

// EditorAPI is what the editor completes: the description of the API and the board's own statuses and labels.
func (s *ExtensionService) EditorAPI(ctx context.Context) (*ExtensionAPIDTO, error) {
	if err := requireReader(ctx); err != nil {
		return nil, err
	}
	d := &ExtensionAPIDTO{Version: luaapi.Version, Editor: luaapi.ForEditor(), Statuses: []ExtensionStatusDTO{}, Labels: []ExtensionLabelDTO{}}
	statuses, err := s.statuses.AllStatuses(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, x := range statuses {
		if !seen[x.Key] {
			seen[x.Key] = true
			d.Statuses = append(d.Statuses, ExtensionStatusDTO{x.Key, x.Label, x.Category})
		}
	}
	for _, x := range extdev.StandardStatuses {
		d.TestStatuses = append(d.TestStatuses, ExtensionStatusDTO{x.Key, x.Label, x.Category})
	}
	labels, err := s.labels.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range labels {
		d.Labels = append(d.Labels, ExtensionLabelDTO{l.Key, l.Name})
	}
	return d, nil
}

// Source is the code of one version, tests included.
func (s *ExtensionService) Source(ctx context.Context, id string, seq int64) (*ExtensionSourceDTO, error) {
	e, err := s.readable(ctx, id)
	if err != nil {
		return nil, err
	}
	versions, err := s.versionsFor(ctx, e)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(versions, func(v issue.ExtensionVersion) bool { return v.Seq == seq })
	if i < 0 {
		return nil, i18n.NotFound("err.ext.no_version", id)
	}
	d := &ExtensionSourceDTO{Seq: seq, Version: versions[i].Version}
	d.Files, d.Unreadable, err = s.files(ctx, seq)
	return d, err
}

func (s *ExtensionService) files(ctx context.Context, seq int64) (files []ExtensionFileDTO, unreadable string, err error) {
	v, err := s.repo.ExtensionVersion(ctx, seq)
	if err != nil {
		return nil, "", err
	}
	p, err := extension.Read(v.Package)
	if err != nil {
		return nil, i18n.ErrText(i18n.LangOfCtx(ctx), err), nil
	}
	for _, f := range p.Files {
		files = append(files, ExtensionFileDTO{f.Name, f.Text})
	}
	return files, "", nil
}

// Template is what a new rule starts from; the name and the id are checked with everything else.
func (s *ExtensionService) Template(ctx context.Context, id, name string) ([]ExtensionFileDTO, error) {
	if err := requireInstaller(ctx); err != nil {
		return nil, err
	}
	if len(id) < 2 {
		id = "my-rule"
	}
	var out []ExtensionFileDTO
	for _, f := range extdev.Template(id, name) {
		out = append(out, ExtensionFileDTO{f.Name, f.Text})
	}
	return out, nil
}

// editing is what every call that runs code from the editor asks first.
func (s *ExtensionService) editing(ctx context.Context, in []ExtensionFileDTO) (who string, files []extension.File, err error) {
	if err := requireInstaller(ctx); err != nil {
		return "", nil, err
	}
	if s.AllOff() {
		return "", nil, i18n.Invalid("err.ext.all_off")
	}
	size := 0
	for _, f := range in {
		size += len(f.Text)
		files = append(files, extension.File{Name: f.Name, Text: f.Text})
	}
	if size > extension.MaxPackage {
		return "", nil, i18n.Invalid("err.ext.too_big", extension.MaxPackage>>20)
	}
	if len(files) > extension.MaxFiles {
		return "", nil, i18n.Invalid("err.ext.files", extension.MaxFiles)
	}
	return strconv.FormatInt(issue.PrincipalOf(ctx).UserID, 10), files, nil
}

func problemDTO(ctx context.Context, p extdev.Problem) ExtensionProblemDTO {
	d := ExtensionProblemDTO{File: p.File, Line: p.Line, Column: p.Column, Text: p.Err.Error()}
	if m, ok := i18n.Nested(p.Err).(i18n.M); ok {
		d.Text = m.Text(i18n.LangOfCtx(ctx))
	}
	return d
}

// Check says what `doska ext pack` would.
func (s *ExtensionService) Check(ctx context.Context, in []ExtensionFileDTO) ([]ExtensionProblemDTO, error) {
	who, files, err := s.editing(ctx, in)
	if err != nil {
		return nil, err
	}
	type result struct {
		found []extdev.Problem
		err   error
	}
	types := s.typeKeys(ctx)
	r, err := onBench(&s.bench, "check "+who, checkTime, func(ctx context.Context) (r result) {
		r.found, r.err = extdev.Check(ctx, files, types...)
		return r
	})
	if err != nil {
		return nil, err
	}
	if r.err != nil && len(r.found) == 0 {
		return nil, i18n.Invalid("err.ext.editor_time", int(checkTime/time.Second))
	}
	out := []ExtensionProblemDTO{}
	for _, p := range r.found {
		out = append(out, problemDTO(ctx, p))
	}
	return out, nil
}

// Test runs the cases under tests/, outside of any write.
func (s *ExtensionService) Test(ctx context.Context, in []ExtensionFileDTO) (*ExtensionTestsDTO, error) {
	who, files, err := s.editing(ctx, in)
	if err != nil {
		return nil, err
	}
	type result struct {
		done []extdev.Outcome
		all  int
		err  error
	}
	types := s.typeKeys(ctx)
	r, err := onBench(&s.bench, "tests "+who, testsTime, func(ctx context.Context) (r result) {
		r.done, r.all, r.err = extdev.RunAll(ctx, files, types...)
		return r
	})
	if err != nil {
		return nil, err
	}
	out := &ExtensionTestsDTO{Cases: []ExtensionCaseDTO{}, Total: r.all}
	switch {
	case errors.Is(r.err, extdev.ErrNoTests):
		out.Problem = &ExtensionProblemDTO{Text: i18n.M{Key: "err.ext.no_tests"}.Text(i18n.LangOfCtx(ctx))}
		return out, nil
	case errors.Is(r.err, context.DeadlineExceeded):
		return nil, i18n.Invalid("err.ext.editor_time", int(testsTime/time.Second))
	case r.err != nil:
		p := problemDTO(ctx, extdev.Locate(files, r.err))
		out.Problem = &p
		return out, nil
	}
	for _, o := range r.done {
		c := ExtensionCaseDTO{File: o.Case.File, Line: o.Case.Line, Name: o.Case.Name, Passed: o.Passed, Want: o.Case.Want,
			WantText: o.Case.Text, Got: o.Got.Kind, Text: o.Got.Text, Printed: o.Got.Printed}
		if o.Broken.Key != "" {
			c.Text = o.Broken.Text(i18n.LangOfCtx(ctx))
		}
		if o.Passed {
			out.Passed++
		}
		out.Cases = append(out.Cases, c)
	}
	return out, nil
}

// SaveVersion keeps the files as a version next to the one in use; projects get it when somebody installs it.
func (s *ExtensionService) SaveVersion(ctx context.Context, id string, in []ExtensionFileDTO, isNew bool) (*ExtensionVersionDTO, error) {
	_, files, err := s.editing(ctx, in)
	if err != nil {
		return nil, err
	}
	data, err := extension.Zip(files)
	if err != nil {
		return nil, err
	}
	p, err := extension.Read(data)
	if err != nil {
		return nil, err
	}
	if p.ID != id {
		return nil, i18n.Invalid("err.ext.editor_id", id)
	}
	p.Types = s.typeKeys(ctx)
	if _, err := p.Verify(); err != nil {
		return nil, err
	}
	s.installing.Lock()
	defer s.installing.Unlock()
	versions, err := s.repo.ExtensionVersions(ctx, id)
	if err != nil {
		return nil, err
	}
	if isNew && len(versions) > 0 {
		return nil, i18n.Conflict("err.ext.id_taken", id)
	}
	if !isNew && len(versions) == 0 {
		return nil, i18n.NotFound("err.ext.not_found", id)
	}
	for _, v := range versions {
		if v.Version != p.Version {
			continue
		}
		old, err := s.repo.ExtensionVersion(ctx, v.Seq)
		if err != nil {
			return nil, err
		}
		if was, err := extension.Read(old.Package); err != nil || !sameAll(was.Files, p.Files) {
			return nil, i18n.Conflict("err.ext.version_taken", p.Version)
		}
		return &ExtensionVersionDTO{Seq: v.Seq, Version: v.Version, InstalledAt: v.InstalledAt, InstalledBy: v.InstalledBy}, nil
	}
	v := issue.ExtensionVersion{Extension: id, Version: p.Version, Name: p.Name, Author: p.Author, Description: p.Description,
		Package: data, Checks: p.Rules.Stored(), InstalledAt: s.stamp(), InstalledBy: issue.AuditWho(ctx)}
	var seq int64
	err = s.units.Write(ctx, func(tx issue.ExtensionTx) error {
		if seq, err = tx.SaveExtensionVersion(ctx, v); err != nil {
			return err
		}
		return tx.Audit(ctx, v.InstalledBy, extensionSubject(id), issue.Ev("au.ext_saved", p.Name, p.Version))
	})
	if err != nil {
		return nil, err
	}
	return &ExtensionVersionDTO{Seq: seq, Version: v.Version, InstalledAt: v.InstalledAt, InstalledBy: v.InstalledBy, Newer: true}, nil
}
