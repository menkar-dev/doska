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

// Dry run показывает тот же итог, что и применение, а пакет с отказом не оставляет ни меток, ни новых ярлыков.
func TestBulkLabelsDryRunAndRefusal(t *testing.T) {
	_, s, id := bulkServer(t)
	ctx := context.Background()
	task := id["story"] // api, ui
	dry, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{task}, AddLabels: []string{"docs"}, RemoveLabels: []string{"ui"}, CreateLabels: true, DryRun: true, Author: "claude-qa"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(dry.Tasks[0].Tags, ","); got != "api,docs" {
		t.Fatalf("dry_run: метки %q", got)
	}
	if tk, _ := s.Get(ctx, task); strings.Join(tk.Tags, ",") != "api,ui" {
		t.Fatalf("dry_run записал метки: %v", tk.Tags)
	}
	if ls, _ := s.Labels(ctx); hasLabel(ls, "docs") {
		t.Fatal("dry_run создал ярлык")
	}
	if _, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{task, 9999}, AddLabels: []string{"docs"}, CreateLabels: true, Author: "claude-qa"}); err == nil {
		t.Fatal("ждали отказ")
	}
	if tk, _ := s.Get(ctx, task); strings.Join(tk.Tags, ",") != "api,ui" {
		t.Fatalf("отказ оставил метки: %v", tk.Tags)
	}
	if ls, _ := s.Labels(ctx); hasLabel(ls, "docs") {
		t.Fatal("отказ оставил ярлык")
	}
	ok, err := s.BulkEdit(ctx, store.BulkInput{IDs: []int64{task}, AddLabels: []string{"docs"}, RemoveLabels: []string{"ui"}, CreateLabels: true, Author: "claude-qa"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ok.Tasks[0].Tags, ","); got != "api,docs" {
		t.Fatalf("применение: метки %q", got)
	}
}

func hasLabel(ls []*store.Label, key string) bool {
	for _, l := range ls {
		if l.Key == key {
			return true
		}
	}
	return false
}
