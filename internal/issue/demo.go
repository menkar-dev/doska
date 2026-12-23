package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/demo"
	"github.com/menkar-dev/doska/internal/i18n"
)

// Состояния демо-проекта. Пустое — демо на этой доске не ставили и само не встанет.
const (
	DemoPending   = "pending" // база создана этой версией: демо встанет при первом старте
	DemoInstalled = "installed"
	DemoRemoved   = "removed"
)

// DemoState — что знает доска о демо: ключ проекта и его спринты.
type DemoState struct {
	State   string
	Project string
	Sprints []int64
	Tasks   []int64 // задачи, заведённые установкой
}

// DemoRepo — запись и удаление демо целиком, каждое одной транзакцией.
type DemoRepo interface {
	DemoState(ctx context.Context) (DemoState, error)
	// InstallDemo с auto ставит демо только в ожидающую пустую базу; ожидание при этом снимается в любом случае.
	InstallDemo(ctx context.Context, set *demo.Set, author string, auto bool) (DemoState, error)
	// HasOtherProjects — есть ли неархивные проекты кроме except.
	HasOtherProjects(ctx context.Context, except string) (bool, error)
}

// ErrDemoInstalled — отказ поставить демо второй раз.
func ErrDemoInstalled(project string) error {
	return i18n.Conflict("err.demo.installed", project)
}

// Записи журнала и аудита, которые пишет установка демо.

func DemoCreated(typ string, to St) i18n.M {
	return Ev("ev.created", Typ(typ), to, Paren(nil))
}

func DemoMoved(from, to St) i18n.M {
	return Ev("ev.chg", Fld("State"), from, to, Paren(nil))
}

// DemoSprinted — перенос в спринт; carried — из завершённого.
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

// DemoRanks — n рангов подряд после last.
func DemoRanks(last string, n int) []string {
	out := make([]string, n)
	for i := range out {
		last = RankAfter(last)
		out[i] = last
	}
	return out
}

// DemoTx — демо внутри единицы работы настроек.
type DemoTx interface {
	DemoState(ctx context.Context) (DemoState, error)
	// RemoveDemoRest убирает то, чего не забирает удаление проекта (спринты, фильтры, метки, процесс, учётки), и
	// помечает демо снятым. Чужое и используемое остаётся.
	RemoveDemoRest(ctx context.Context) error
}

// RemoveDemo удаляет демо целиком. Карточки, заведённые или перенесённые в демо людьми, уходят только при confirm,
// равном их числу.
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

// HideProject убирает проект из выборок по всей доске (общие отчёты без демо). Только для чтений.
func HideProject(ctx context.Context, project string) context.Context {
	return context.WithValue(ctx, hiddenKey{}, project)
}

// HiddenProject — убранный HideProject проект; "" — никакой.
func HiddenProject(ctx context.Context) string {
	p, _ := ctx.Value(hiddenKey{}).(string)
	return p
}
