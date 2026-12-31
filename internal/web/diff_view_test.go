package web

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func TestHistoryDiff(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	s := mustLogin(t, srv, "owner", "owner-password-1")
	s.want(t, "POST", "/api/v1/fields", map[string]any{"name": "Note", "type": "text", "multiline": true}, 201)
	var tk struct{ Key string }
	if err := json.Unmarshal(s.want(t, "POST", "/api/v1/issues", map[string]any{"project": "infra", "title": "T", "description": "first line\nport 80"}, 201), &tk); err != nil {
		t.Fatal(err)
	}
	issue := "/api/v1/issues/" + tk.Key
	for _, p := range []map[string]any{
		{"description": "first line\nport 443"},
		{"description": "<script>x</script>\nport 443"},
		{"fields": map[string]any{"cf_note": "alpha\nbravo"}},
		{"fields": map[string]any{"cf_note": "alpha\ncharlie"}},
		{"fields": map[string]any{"cf_note": "short"}},
		{"fields": map[string]any{"cf_note": "delta\necho"}},
		{"fields": map[string]any{"cf_note": nil}},
	} {
		s.want(t, "PATCH", issue, p, 200)
	}
	if log := string(s.want(t, "GET", issue+"/events", nil, 200)); strings.Contains(log, "bravo") || strings.Contains(log, "charlie") {
		t.Errorf("the journal answer grew by the old text of a field: %s", log)
	}
	links := regexp.MustCompile(`data-diff="(/browse/[^"]+)"`)
	found := func() (out []string) {
		for _, m := range links.FindAllStringSubmatch(string(s.want(t, "GET", "/browse/"+tk.Key, nil, 200)), -1) {
			out = append(out, m[1])
		}
		return out
	}
	has := func(path string, want ...string) {
		t.Helper()
		got := string(s.want(t, "GET", path, nil, 200))
		got = strings.NewReplacer("<mark>", "[", "</mark>", "]").Replace(got)
		got = regexp.MustCompile(`<div class="dl (\w+)"><span class="ds">[^<]*</span><span class="dt">([^<]*)</span></div>`).ReplaceAllString(got, "$1:$2;")
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in %s", path, w, got)
			}
		}
	}
	got := found()
	// description twice; the field: long to long, long to short, short to long, long to nothing
	if len(got) != 6 {
		t.Fatalf("diffs on the page: %v", got)
	}
	has(got[0], "same:first line;del:port [80];add:port [443];")
	has(got[1], "&lt;script&gt;", "same:port 443;")
	has(got[2], "same:alpha;del:bravo;add:charlie;")
	has(got[3], "del:alpha;del:charlie;add:short;")
	has(got[4], "del:short;add:delta;add:echo;")
	has(got[5], "del:delta;del:echo;")

	var c struct{ ID int64 }
	if err := json.Unmarshal(s.want(t, "POST", issue+"/comments", map[string]any{"text": "Привет, мир"}, 201), &c); err != nil {
		t.Fatal(err)
	}
	comment := fmt.Sprintf("/api/v1/comments/%d", c.ID)
	s.want(t, "PATCH", comment, map[string]any{"text": "Привет, доска"}, 200)
	s.want(t, "PATCH", comment, map[string]any{"text": "Пока, доска"}, 200)
	versions := fmt.Sprintf("/browse/%s/diff/%d/", tk.Key, c.ID)
	has(versions+"0", "del:Привет, [мир];add:Привет, [доска];")
	has(versions+"1", "[Пока], доска")
	s.want(t, "GET", versions+"2", nil, 404)
	s.want(t, "GET", "/browse/"+tk.Key+"/diff/999/0", nil, 404)

	s.want(t, "DELETE", comment+"/history", nil, 200)
	s.want(t, "GET", versions+"0", nil, 404)
	for _, l := range found() {
		if strings.HasPrefix(l, versions) {
			t.Errorf("an erased version still offers a diff: %s", l)
		}
	}
}
