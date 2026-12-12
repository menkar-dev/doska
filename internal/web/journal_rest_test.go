package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

type journalPage struct {
	Items   []map[string]any `json:"items"`
	Total   int              `json:"total"`
	HasMore bool             `json:"has_more"`
}

func journalFixture(t *testing.T) (*readFixture, *httptest.Server, []int64) {
	t.Helper()
	f := newViewFixture(t) // 6 комментариев: dev, review, dev, review(длинный), qa, claude
	h, err := NewHandler(f.m.st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	d, _ := f.m.st.Detail(context.Background(), f.id)
	var ids []int64
	for _, e := range d.Log {
		if e.Kind == "comment" {
			ids = append(ids, e.ID)
		}
	}
	return f, ts, ids
}

func getJournal(t *testing.T, ts *httptest.Server, path string) journalPage {
	t.Helper()
	var p journalPage
	if err := json.Unmarshal(call(t, ts, "GET", path, nil, 200), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func heads(p journalPage) string {
	var r []string
	for _, e := range p.Items {
		r = append(r, strings.Fields(e["text"].(string))[0])
	}
	return strings.Join(r, ",")
}

func TestRESTJournalCommentsPaging(t *testing.T) {
	f, ts, ids := journalFixture(t)
	base := "/api/tasks/" + f.key + "/comments"
	p := getJournal(t, ts, base)
	if len(p.Items) != 6 || p.Total != 6 || p.HasMore {
		t.Fatalf("все: %d total=%d more=%v", len(p.Items), p.Total, p.HasMore)
	}
	p = getJournal(t, ts, base+"?limit=2")
	if heads(p) != "qa-отчёт,ведущий" || !p.HasMore || p.Total != 6 {
		t.Fatalf("последние 2: %s more=%v", heads(p), p.HasMore)
	}
	p = getJournal(t, ts, fmt.Sprintf("%s?limit=2&before=%d", base, ids[4]))
	if heads(p) != "dev-отчёт-2,review-2" || !p.HasMore {
		t.Fatalf("before: %s", heads(p))
	}
	p = getJournal(t, ts, fmt.Sprintf("%s?limit=2&after=%d", base, ids[1]))
	if heads(p) != "dev-отчёт-2,review-2" || !p.HasMore {
		t.Fatalf("after: %s", heads(p))
	}
	p = getJournal(t, ts, fmt.Sprintf("%s?limit=5&after=%d", base, ids[3]))
	if heads(p) != "qa-отчёт,ведущий" || p.HasMore {
		t.Fatalf("after до конца: %s more=%v", heads(p), p.HasMore)
	}
	p = getJournal(t, ts, base+"?after=0&limit=2")
	if heads(p) != "dev-отчёт,review-1" || !p.HasMore {
		t.Fatalf("after=0: %s", heads(p))
	}
	for _, bad := range []string{"before=1&after=1", "limit=0", "limit=x", "limit=501", "before=-1", "after=x", "max_text=x"} {
		call(t, ts, "GET", base+"?"+bad, nil, 400)
	}
	call(t, ts, "GET", "/api/tasks/NOPE-1/comments", nil, 404)
}

func TestRESTJournalFilters(t *testing.T) {
	f, ts, _ := journalFixture(t)
	base := "/api/tasks/" + f.key + "/comments"
	if p := getJournal(t, ts, base+"?author=claude-dev"); heads(p) != "dev-отчёт,dev-отчёт-2" || p.Total != 2 {
		t.Fatalf("author: %s total=%d", heads(p), p.Total)
	}
	if p := getJournal(t, ts, base+"?author=CLAUDE-QA&limit=1"); heads(p) != "qa-отчёт" {
		t.Fatalf("author без регистра: %s", heads(p))
	}
	if _, err := f.m.st.Comment(context.Background(), f.id, "claude-dev-2", "dev2-отчёт"); err != nil {
		t.Fatal(err)
	}
	if p := getJournal(t, ts, base+"?role=dev"); heads(p) != "dev-отчёт,dev-отчёт-2,dev2-отчёт" {
		t.Fatalf("role: %s", heads(p))
	}
	if p := getJournal(t, ts, base+"?author=claude-dev"); heads(p) != "dev-отчёт,dev-отчёт-2" {
		t.Fatalf("author точный: %s", heads(p))
	}
	p := getJournal(t, ts, base+"?author=claude-review&max_text=10")
	last := p.Items[len(p.Items)-1]
	if last["truncated"] != true || len([]rune(last["text"].(string))) != 10 {
		t.Fatalf("max_text: %v", last)
	}
	if p.Items[0]["truncated"] != nil {
		t.Fatalf("короткий не должен резаться: %v", p.Items[0])
	}
	ev := getJournal(t, ts, "/api/tasks/"+f.key+"/events")
	if len(ev.Items) == 0 {
		t.Fatal("событий нет")
	}
	for _, e := range ev.Items {
		if e["kind"] != "event" {
			t.Fatalf("в events не событие: %v", e)
		}
	}
	for _, e := range getJournal(t, ts, base).Items {
		if e["kind"] != "comment" {
			t.Fatalf("в comments не комментарий: %v", e)
		}
	}
}

func TestRESTJournalDeletedAndArchived(t *testing.T) {
	f, ts, ids := journalFixture(t)
	ctx := context.Background()
	if err := f.m.st.DeleteComment(ctx, ids[0], "claude-dev", true); err != nil {
		t.Fatal(err)
	}
	d, _ := f.m.st.Detail(ctx, f.id)
	p := getJournal(t, ts, "/api/tasks/"+f.key+"/comments")
	var got, want []byte
	for _, e := range d.Log {
		if e.ID == ids[0] {
			want, _ = json.Marshal(e)
		}
	}
	for _, e := range p.Items {
		if int64(e["id"].(float64)) == ids[0] {
			got, _ = json.Marshal(e)
		}
	}
	var gm, wm map[string]any
	json.Unmarshal(got, &gm)
	json.Unmarshal(want, &wm)
	if len(wm) == 0 || fmt.Sprint(gm) != fmt.Sprint(wm) || gm["deleted_at"] == nil || gm["text"] != "" {
		t.Fatalf("удалённый комментарий не как в журнале:\n%s\n%s", got, want)
	}
	if _, err := f.m.st.ArchiveProject(ctx, "infra", true, "test"); err != nil {
		t.Fatal(err)
	}
	if p := getJournal(t, ts, "/api/tasks/"+f.key+"/comments"); len(p.Items) != 6 {
		t.Fatalf("архив: %d", len(p.Items))
	}
	getJournal(t, ts, "/api/tasks/"+f.key+"/events")
}

func TestRESTJournalRespectsAccess(t *testing.T) {
	w, _ := accessSetup(t)
	tKey, dKey := fmt.Sprint(w.tID), fmt.Sprint(w.dID)
	w.a.want(t, "GET", "/api/tasks/"+tKey+"/comments", nil, 404)
	w.a.want(t, "GET", "/api/tasks/"+tKey+"/events", nil, 404)
	w.b.want(t, "GET", "/api/tasks/"+dKey+"/comments", nil, 404)
	out := w.b.want(t, "GET", "/api/tasks/"+tKey+"/comments", nil, 200)
	if !strings.Contains(string(out), "hello @alice") {
		t.Fatalf("viewer не видит комментарий: %s", out)
	}
}
