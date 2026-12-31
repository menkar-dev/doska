package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// The return to the savepoint runs under the limit of the read: with a millisecond left it could fail and take the
// person's change with it.
func TestReadIsNotStartedAtTheVeryEnd(t *testing.T) {
	if err := (ruleReadRepo{}).read(context.Background(), minRead-1, nil); !errors.Is(err, issue.ErrRuleTime) {
		t.Error(err)
	}
	var lost *issue.RuleLostError
	if err := (ruleReadRepo{}).read(context.Background(), minRead+time.Millisecond, nil); !errors.As(err, &lost) {
		t.Error("the check of the time comes first: ", err)
	}
}

func TestOwnerStaysTheOwnerInASearch(t *testing.T) {
	ctx := issue.WithWriter(context.Background(), &issue.Principal{UserID: 1, Name: "ann", Author: "ann", Owner: true, Admin: true})
	if got, want := issue.Me(ruleReader(ctx, "infra")), issue.Me(ctx); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	if p := issue.WriterOf(ruleReader(ctx, "infra")); p.Admin || len(p.Roles) != 1 {
		t.Errorf("a rule sees one project: %+v", p)
	}
}
