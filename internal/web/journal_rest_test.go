package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

type journalPage struct {
	Items      []map[string]any `json:"items"`
	NextCursor *string          `json:"next_cursor"`
	Total      int              `json:"total"`
	HasMore    bool             `json:"has_more"`
}

func journalFixture(t *testing.T) (*readFixture, *httptest.Server, []int64) {
	t.Helper()
	f := newViewFixture(t) // 6 комментариев: dev, review, dev, review(длинный), qa, claude
	h, err := newEnrollingHandler(f.m.st, nil, Config{AllowedHosts: []string{"*"}})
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

// walk листает ресурс по курсору, отдавая тексты в порядке выдачи; between вызывается после каждой страницы.
func walk(t *testing.T, ts *httptest.Server, base string, limit int, between func()) (texts []string, pages int) {
	t.Helper()
	cursor := ""
	for {
		q := fmt.Sprintf("%s&limit=%d", base, limit)
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		p := getJournal(t, ts, q)
		for _, e := range p.Items {
			texts = append(texts, e["text"].(string))
		}
		pages++
		if between != nil {
			between()
		}
		if !p.HasMore {
			if p.NextCursor != nil {
				t.Fatal("next_cursor при has_more=false")
			}
			return
		}
		if p.NextCursor == nil || pages > 50 {
			t.Fatalf("has_more без next_cursor: %+v", p)
		}
		cursor = *p.NextCursor
	}
}

func TestRESTJournalCursorPaging(t *testing.T) {
	f, ts, _ := journalFixture(t)
	base := "/api/tasks/" + f.key + "/comments"
	p := getJournal(t, ts, base)
	if len(p.Items) != 6 || p.Total != 6 || p.HasMore || p.NextCursor != nil || heads(p) != "ведущий,qa-отчёт,review-2,dev-отчёт-2,review-1,dev-отчёт" {
		t.Fatalf("по умолчанию (-created): %s total=%d more=%v", heads(p), p.Total, p.HasMore)
	}
	p = getJournal(t, ts, base+"?limit=2&sort=created")
	if heads(p) != "dev-отчёт,review-1" || !p.HasMore || p.NextCursor == nil || p.Total != 6 {
		t.Fatalf("created: %s", heads(p))
	}
	call(t, ts, "GET", base+"?limit=2&sort=created&cursor="+*p.NextCursor+"&sort=created", nil, 200)

	for _, sort := range []string{"-created", "created"} {
		texts, pages := walk(t, ts, base+"?sort="+sort, 4, nil)
		if len(texts) != 6 || pages != 2 {
			t.Fatalf("%s: %d записей на %d страницах", sort, len(texts), pages)
		}
		seen := map[string]bool{}
		for _, x := range texts {
			if seen[x] {
				t.Fatalf("%s: дубль %q", sort, x)
			}
			seen[x] = true
		}
	}
	// Дописывание между страницами: при created новые записи доезжают в хвосте, при -created не мешают.
	n := 0
	add := func() {
		n++
		if _, err := f.m.st.Comment(context.Background(), f.id, "claude", fmt.Sprintf("новый-%d", n)); err != nil {
			t.Fatal(err)
		}
	}
	texts, _ := walk(t, ts, base+"?sort=-created", 2, add)
	if len(texts) != 6 || texts[0] != "ведущий" {
		t.Fatalf("-created с дописыванием: %v", texts)
	}
	texts, _ = walk(t, ts, base+"?sort=created", 2, add)
	seen := map[string]bool{}
	for _, x := range texts {
		if seen[x] {
			t.Fatalf("created с дописыванием: дубль %q", x)
		}
		seen[x] = true
	}
	if len(texts) < 12 || texts[0] != "dev-отчёт" {
		t.Fatalf("created с дописыванием: %v", texts)
	}
}

func TestRESTJournalCursorAndParamErrors(t *testing.T) {
	f, ts, _ := journalFixture(t)
	base := "/api/tasks/" + f.key + "/comments"
	cur := *getJournal(t, ts, base+"?limit=1").NextCursor
	call(t, ts, "GET", base+"?limit=1&cursor="+cur, nil, 200)
	for _, bad := range []string{
		"cursor=" + cur + "&sort=created", // другой sort
		"cursor=" + cur + "&author=claude-dev",
		"cursor=" + cur + "&role=dev",
		"cursor=!!!", "cursor=" + cur[:len(cur)-3], "cursor=" + base64.RawURLEncoding.EncodeToString([]byte("x|y")),
		"sort=newest", "limit=0", "limit=x", "limit=501", "limit=-1", "max_text=x",
	} {
		if out := call(t, ts, "GET", base+"?"+bad, nil, 400); !strings.Contains(string(out), "error") {
			t.Fatalf("%s: %s", bad, out)
		}
	}
	// Курсор с фильтром работает только с тем же фильтром.
	pf := getJournal(t, ts, base+"?role=dev&limit=1")
	if pf.NextCursor == nil {
		t.Fatal("нет курсора")
	}
	call(t, ts, "GET", base+"?role=dev&limit=1&cursor="+*pf.NextCursor, nil, 200)
	call(t, ts, "GET", base+"?role=qa&limit=1&cursor="+*pf.NextCursor, nil, 400)
	for _, ok := range []string{"limit=1", "limit=500"} {
		call(t, ts, "GET", base+"?"+ok, nil, 200)
	}
	call(t, ts, "GET", "/api/tasks/NOPE-1/comments", nil, 404)
}

func TestRESTJournalFilters(t *testing.T) {
	f, ts, _ := journalFixture(t)
	base := "/api/tasks/" + f.key + "/comments"
	if p := getJournal(t, ts, base+"?author=claude-dev"); heads(p) != "dev-отчёт-2,dev-отчёт" || p.Total != 2 {
		t.Fatalf("author: %s total=%d", heads(p), p.Total)
	}
	if p := getJournal(t, ts, base+"?author=CLAUDE-QA&limit=1"); heads(p) != "qa-отчёт" {
		t.Fatalf("author без регистра: %s", heads(p))
	}
	if _, err := f.m.st.Comment(context.Background(), f.id, "claude-dev-2", "dev2-отчёт"); err != nil {
		t.Fatal(err)
	}
	if p := getJournal(t, ts, base+"?role=dev"); heads(p) != "dev2-отчёт,dev-отчёт-2,dev-отчёт" {
		t.Fatalf("role: %s", heads(p))
	}
	if p := getJournal(t, ts, base+"?author=claude-dev"); heads(p) != "dev-отчёт-2,dev-отчёт" {
		t.Fatalf("author точный: %s", heads(p))
	}
	p := getJournal(t, ts, base+"?author=claude-review&max_text=10")
	if p.Items[0]["truncated"] != true || len([]rune(p.Items[0]["text"].(string))) != 10 {
		t.Fatalf("max_text: %v", p.Items[0])
	}
	if p.Items[1]["truncated"] != nil {
		t.Fatalf("короткий не должен резаться: %v", p.Items[1])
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
	for _, e := range service.EntryDTOs(d.Log) {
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
