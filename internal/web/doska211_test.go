package web

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// DOSKA-211: пакетная правка меток меняет только названные: add — объединение, remove — вычитание.
func TestBulkLabelsAreMergedNotReplaced(t *testing.T) {
	srv, s, id := bulkServer(t)
	ctx := context.Background()
	for _, k := range []string{"docs", "ops"} {
		store.Must(t, store.ErrOnly(s.CreateLabel(ctx, store.LabelInput{Key: k, Author: "test"})))
	}
	tags := func(task int64) string {
		t.Helper()
		tk, err := s.Get(ctx, task)
		if err != nil {
			t.Fatal(err)
		}
		got := append([]string(nil), tk.Tags...)
		sort.Strings(got)
		return strings.Join(got, ",")
	}
	reset := func(task int64) {
		t.Helper()
		call(t, srv, "PATCH", "/api/v1/issues/"+strconv.FormatInt(task, 10), map[string]any{"author": "claude-qa", "tags": []string{"api", "ui", "ops"}}, 200)
		if got := tags(task); got != "api,ops,ui" {
			t.Fatalf("исходные метки: %s", got)
		}
	}
	task := id["story"]
	cases := []struct {
		name string
		do   func()
		want string
	}{
		{"REST bulk add", func() {
			call(t, srv, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{task}, "add_labels": []string{"docs"}, "author": "claude-qa"}, 200)
		}, "api,docs,ops,ui"},
		{"REST bulk remove", func() {
			call(t, srv, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{task}, "remove_labels": []string{"ui"}, "author": "claude-qa"}, 200)
		}, "api,ops"},
		{"REST bulk add+remove", func() {
			call(t, srv, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{task}, "add_labels": []string{"docs"}, "remove_labels": []string{"api"}, "author": "claude-qa"}, 200)
		}, "docs,ops,ui"},
		{"Store.BulkEdit add", func() {
			if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{task}, AddLabels: []string{"docs"}, Author: "claude-qa"}); err != nil {
				t.Fatal(err)
			}
		}, "api,docs,ops,ui"},
		{"REST command tag", func() {
			call(t, srv, "POST", "/api/v1/command", map[string]any{"ids": []int64{task}, "command": "tag docs", "author": "claude-qa"}, 200)
		}, "api,docs,ops,ui"},
		{"REST command untag", func() {
			call(t, srv, "POST", "/api/v1/command", map[string]any{"ids": []int64{task}, "command": "untag ui", "author": "claude-qa"}, 200)
		}, "api,ops"},
	}
	for _, c := range cases {
		reset(task)
		c.do()
		if got := tags(task); got != c.want {
			t.Errorf("%s: метки %q, ожидалось %q", c.name, got, c.want)
		}
	}
}
