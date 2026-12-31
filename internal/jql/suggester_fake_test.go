package jql

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

type fakeRepo struct{ issue.SuggestRepo }

func (fakeRepo) ValidateJQL(context.Context, string) error              { return nil }
func (fakeRepo) CustomFields(context.Context) ([]issue.FieldDef, error) { return nil, nil }
func (fakeRepo) TaskCounts(context.Context, string) (map[string]int, error) {
	return map[string]int{}, nil
}
func (fakeRepo) Labels(context.Context, bool) ([]issue.SuggestLabel, error) {
	return []issue.SuggestLabel{{Key: "ui", Color: "#fff", Tasks: 3}}, nil
}

func TestSuggesterLabelsFromPort(t *testing.T) {
	g := NewSuggester(fakeRepo{}, nil)
	res, err := g.JQLSuggest(context.Background(), "label = ", -1)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Text != "ui" || res.Items[0].Count == nil || *res.Items[0].Count != 3 {
		t.Fatalf("метка из порта: %+v", res.Items)
	}
}
