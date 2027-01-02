package issue

import (
	"context"
	"strings"
)

// UserID 0 is owner (also the shared token and no login), whose issues are found by name; others' by link only.
type Self struct {
	Author string
	UserID int64
}

func Me(ctx context.Context) Self {
	p := WriterOf(ctx)
	if p == nil || p.Owner || p.UserID == 0 {
		return Self{Author: Owner()}
	}
	return Self{Author: p.Author, UserID: p.UserID}
}

// NormAssignee for a value written by the caller: "me" is the caller.
func AssigneeValue(ctx context.Context, a string) string {
	if strings.EqualFold(strings.TrimSpace(a), "me") {
		return Me(ctx).Author
	}
	return NormAssignee(a)
}
