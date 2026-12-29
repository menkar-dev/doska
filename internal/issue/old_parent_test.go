package issue

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

type parented struct {
	*accTasks
	parent int64
}

func (p parented) ParentOf(context.Context, int64) (int64, error) { return p.parent, nil }

func TestOldParentIsCheckedAgainInTheWrite(t *testing.T) {
	a, tasks := newAccess(true)
	a.Tasks = parented{tasks, 0}
	ctx, none := Guarded(context.Background()), ""
	if err := a.CheckTargets(ctx, Patch{Parent: &none}, 1); err != nil {
		t.Fatal(err)
	}
	if err := RunGuards(ctx, parented{tasks, 0}); err != nil {
		t.Errorf("nothing changed: %v", err)
	}
	// a hidden parent appeared between the check and the write
	if err := RunGuards(ctx, parented{tasks, 3}); !errors.Is(err, i18n.ErrForbidden) {
		t.Errorf("hidden parent: %v", err)
	}
}
