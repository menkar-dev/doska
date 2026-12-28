package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/demo"
	"github.com/menkar-dev/doska/internal/i18n"
)

const (
	DemoPending   = "pending" // демо встанет при первом старте
	DemoInstalled = "installed"
	DemoRemoved   = "removed"
)

type DemoState struct {
	State   string
	Project string
	Sprints []int64
	Tasks   []int64
}

type DemoRepo interface {
	DemoState(ctx context.Context) (DemoState, error)
	// auto — только в ожидающую пустую базу; ожидание снимается в любом случае.
	InstallDemo(ctx context.Context, set *demo.Set, author string, auto bool) (DemoState, error)
	// Неархивные, кроме except.
	HasOtherProjects(ctx context.Context, except string) (bool, error)
}

func ErrDemoInstalled(project string) error {
	return i18n.Conflict("err.demo.installed", project)
}

func DemoCreated(typ string, to St) i18n.M {
	return Ev("ev.created", Typ(typ), to, Paren(nil))
}

func DemoMoved(from, to St) i18n.M {
	return Ev("ev.chg", Fld("State"), from, to, Paren(nil))
}

func DemoSprinted(from, to string, carried bool) i18n.M {
	why := Paren(nil)
	if carried {
		why = Paren{Ev("ev.why_sprint_done", from)}
	}
	return Ev("ev.chg", Fld("Sprint"), from, to, why)
}

func DemoAttached(name string, size int64) i18n.M {
	return Ev("ev.attach_added", name, HumanSize(size))
}

func DemoAudit(removed bool) i18n.M {
	if removed {
		return Ev("au.demo_removed")
	}
	return Ev("au.demo_installed")
}

func DemoRanks(last string, n int) []string {
	out := make([]string, n)
	for i := range out {
		last = RankAfter(last)
		out[i] = last
	}
	return out
}

type DemoTx interface {
	DemoState(ctx context.Context) (DemoState, error)
	// Чужое и используемое остаётся.
	RemoveDemoRest(ctx context.Context) error
}

// Карточки, заведённые или перенесённые в демо людьми, уходят только при confirm, равном их числу.
func RemoveDemo(ctx context.Context, units AdminRepo, confirm int, author string) error {
	if units.HasBackup() {
		if err := units.Backup(ctx); err != nil {
			return i18n.NewMsg(nil, "err.backup.before_delete", []any{i18n.Nested(err)})
		}
	}
	author = AuthorOr(author)
	return units.Write(ctx, func(atx AdminTx) error {
		d := atx.DemoTx()
		st, err := d.DemoState(ctx)
		if err != nil {
			return err
		}
		if st.State != DemoInstalled {
			return i18n.NotFound("err.nf.demo")
		}
		tx := atx.ProjectTx()
		_, found, err := tx.ProjectDetail(ctx, st.Project)
		if err != nil {
			return err
		}
		if found {
			tasks, err := tx.ProjectTasks(ctx, st.Project, false)
			if err != nil {
				return err
			}
			own := make(map[int64]bool, len(st.Tasks))
			for _, id := range st.Tasks {
				own[id] = true
			}
			var added []Ref
			for _, t := range tasks {
				if !own[t.ID] {
					added = append(added, t)
				}
			}
			if len(added) > 0 && confirm != len(added) {
				return NewConfirmError(added, len(added), "err.demo.delete_confirm", len(added), len(added))
			}
			if err := purgeProject(ctx, atx, st.Project, tasks, author); err != nil {
				return err
			}
		}
		if err := d.RemoveDemoRest(ctx); err != nil {
			return err
		}
		return atx.Audit(ctx, author, ProjectSubject(st.Project), DemoAudit(true))
	})
}

type hiddenKey struct{}

// Только для чтений.
func HideProject(ctx context.Context, project string) context.Context {
	return context.WithValue(ctx, hiddenKey{}, project)
}

func HiddenProject(ctx context.Context) string {
	p, _ := ctx.Value(hiddenKey{}).(string)
	return p
}
