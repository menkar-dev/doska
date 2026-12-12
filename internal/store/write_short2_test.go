package store

import (
	"context"
	"strings"
	"testing"
)

// «До» читается в транзакции правки и полностью оформлено (теги, родитель), а bulk читает одним списком.
func TestUpdateWithBeforeSnapshot(t *testing.T) {
	st, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	id := Mk(t, st, "T", func(n *NewTask) { n.Project = "infra"; n.Tags = []string{"a"}; n.CreateLabels = true })
	tags := []string{"b"}
	st.CreateProject(ctx, ProjectInput{Key: "web", Author: "test"})
	before, after, err := st.UpdateWithBefore(ctx, id, Patch{Tags: &tags, CreateLabels: true, Author: "claude-test"})
	if err != nil || before == nil || after == nil {
		t.Fatalf("%v %v %v", before, after, err)
	}
	if strings.Join(before.Tags, ",") != "a" || strings.Join(after.Tags, ",") != "b" {
		t.Fatalf("до %v, после %v", before.Tags, after.Tags)
	}
}
