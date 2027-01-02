package web

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

func TestSuggestREST(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "один", "project": "infra", "type": "bug", "author": "owner"}, 201)
	var r jql.Suggestion
	body := call(t, srv, "GET", "/api/jql/suggest?"+url.Values{"q": {"type = b"}, "pos": {"8"}}.Encode(), nil, 200)
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatal(err)
	}
	if r.Context != "value" || r.Prefix != "b" || find(&r, "bug") == nil || *find(&r, "bug").Count != 1 {
		t.Errorf("REST: %s", body)
	}
	// No pos means the end; an empty q gives fields.
	json.Unmarshal(call(t, srv, "GET", "/api/jql/suggest?q=status+%3D+", nil, 200), &r)
	if r.Context != "value" || r.Pos != 9 {
		t.Errorf("без pos: %+v", r)
	}
	json.Unmarshal(call(t, srv, "GET", "/api/jql/suggest", nil, 200), &r)
	if r.Context != "field" || len(r.Items) == 0 {
		t.Errorf("пустой q: %+v", r)
	}
	var marks struct{ Tokens []jql.Token }
	json.Unmarshal(call(t, srv, "GET", "/api/jql/suggest?q=%D0%B9+%3D+1", nil, 200), &marks)
	if want := []jql.Token{{Kind: jql.TokField, From: 0, To: 1}, {Kind: jql.TokOperator, From: 2, To: 3}, {Kind: jql.TokValue, From: 4, To: 5}}; !slices.Equal(marks.Tokens, want) {
		t.Errorf("tokens: %+v", marks.Tokens)
	}
	// Always an array, never null.
	if b := call(t, srv, "GET", "/api/jql/suggest?q=title+~+", nil, 200); !strings.Contains(string(b), `"items": []`) && !strings.Contains(string(b), `"items":[]`) {
		t.Errorf("items у пустой подсказки: %s", b)
	}
	call(t, srv, "GET", "/api/jql/suggest?q=a&pos=x", nil, 400)
	call(t, srv, "GET", "/api/jql/suggest?q=a&pos=-1", nil, 400)
	call(t, srv, "GET", "/api/jql/suggest?q="+strings.Repeat("a", jql.JqlMaxLen+1), nil, 400)
}

// "|" marks the cursor.
func sg(t *testing.T, s *store.Store, q string) *jql.Suggestion {
	t.Helper()
	rs := []rune(q)
	pos := -1
	for i, r := range rs {
		if r == '|' {
			pos = i
			rs = append(rs[:i], rs[i+1:]...)
			break
		}
	}
	res, err := suggester(s).JQLSuggest(context.Background(), string(rs), pos)
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	return res
}

func texts(r *jql.Suggestion) []string {
	out := []string{}
	for _, it := range r.Items {
		out = append(out, it.Text)
	}
	return out
}

func find(r *jql.Suggestion, text string) *jql.SuggestItem {
	for i := range r.Items {
		if r.Items[i].Text == text {
			return &r.Items[i]
		}
	}
	return nil
}

func wantTexts(t *testing.T, q string, r *jql.Suggestion, ctx string, texts_ ...string) {
	t.Helper()
	if r.Context != ctx {
		t.Errorf("%q: контекст %q, ждали %q (%v)", q, r.Context, ctx, texts(r))
	}
	for _, w := range texts_ {
		if find(r, w) == nil {
			t.Errorf("%q: нет %q среди %v", q, w, texts(r))
		}
	}
}
