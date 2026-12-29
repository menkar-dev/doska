package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// A reader of "infra" only; the blockers live in "zebra" and, for the visible ones, in "infra".
type blockerReader struct {
	*oneProject
	session *sess
	token   string
	// the blocked issue, its blockers
	mine, theirs, theirs2, visible int64
}

func newBlockerReader(t *testing.T) blockerReader {
	t.Helper()
	b := blockerReader{oneProject: newOneProject(t)}
	ctx := context.Background()
	user, session := newUser(t, b.admin, "rita")
	bot := b.agent(t, "bot-reader", "dev")
	for _, id := range []int64{user.ID, bot} {
		setRole(t, b.admin, "infra", id, "developer")
		for _, p := range []string{"other", "zebra"} {
			setRole(t, b.admin, p, id, "")
		}
	}
	b.session, b.token = session, issueToken(t, b.admin, bot).Token
	b.mine = b.card(t, "infra", "the blocked one")
	b.theirs, b.theirs2 = b.card(t, "zebra", "walrus first"), b.card(t, "zebra", "walrus second")
	b.visible = b.card(t, "infra", "plain blocker")
	b.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", b.mine), map[string]any{"assignee": "bot-reader"}, 200)
	for _, id := range []int64{b.theirs, b.theirs2, b.visible} {
		store.Must(t, b.st.Link(ctx, id, "blocks", b.mine, "test"))
	}
	return b
}

func (b blockerReader) status(t *testing.T, id int64, status string) {
	t.Helper()
	b.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"status": status}, 200)
}

func (b blockerReader) key(t *testing.T, id int64) string {
	t.Helper()
	task, err := b.st.Get(context.Background(), id)
	store.Must(t, err)
	return task.Key
}

// every place that prints the journal, as the reader
func (b blockerReader) views(t *testing.T) map[string]string {
	t.Helper()
	get := func(path string) string {
		return string(b.session.want(t, "GET", path, nil, 200))
	}
	tool := func(name string, args map[string]any) string {
		ok, text := mcpTool(t, b.srv, b.token, name, args)
		if !ok {
			t.Fatalf("%s: %s", name, text)
		}
		return text
	}
	key := b.key(t, b.mine)
	out := map[string]string{
		"rest":          get(fmt.Sprintf("/api/v1/issues/%d", b.mine)),
		"page":          get("/browse/" + key),
		"activity":      get("/api/v1/activity?limit=100"),
		"notifications": tool("my_notifications", map[string]any{"all": true, "author": "bot-reader"}),
		"mcp task":      tool("get_task", map[string]any{"id": key, "comments": 50, "log_kinds": []string{"all"}}),
		"mcp activity":  tool("project_activity", map[string]any{"project": "infra", "limit": 100}),
	}
	var events []int64
	rows, err := b.st.DB.Query(fmt.Sprintf(`SELECT id FROM entries WHERE task_id = %d AND kind = 'event' ORDER BY id`, b.mine))
	store.Must(t, err)
	for rows.Next() {
		var id int64
		store.Must(t, rows.Scan(&id))
		events = append(events, id)
	}
	store.Must(t, rows.Close())
	for _, id := range events {
		// an entry naming a hidden issue in another way is not found at all
		if ok, text := mcpTool(t, b.srv, b.token, "comment_history", map[string]any{"id": id}); ok {
			out["mcp history"] += text
		}
		if code, body := b.session.do(t, "GET", fmt.Sprintf("/api/v1/comments/%d/history", id), nil); code == 200 {
			out["rest history"] += string(body)
		}
	}
	return out
}

func (b blockerReader) check(t *testing.T, want ...string) {
	t.Helper()
	for where, out := range b.views(t) {
		if found := b.foreign(out, b.theirs, b.theirs2); found != "" {
			t.Errorf("%s names the hidden blocker: …%s…", where, found)
		}
		if where == "notifications" {
			continue
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s lacks %q: %.600s", where, w, out)
			}
		}
	}
}

func TestBlockerEntriesFollowTheReader(t *testing.T) {
	b := newBlockerReader(t)
	b.status(t, b.theirs, "done")
	b.check(t, "A blocking task is closed; still open: ", "other tasks", "plain blocker")
	b.status(t, b.theirs, "todo")
	b.check(t, "A blocking task is open again")
	b.status(t, b.theirs, "done")
	b.status(t, b.theirs2, "done")
	b.status(t, b.visible, "done")
	// the last one closed is visible: its key and title stay
	b.check(t, "Unblocked: "+b.key(t, b.visible)+" plain blocker")
	b.status(t, b.theirs, "todo")
	b.status(t, b.theirs, "done")
	b.check(t, "Unblocked: the last blocking task is closed")
	if ok, text := mcpTool(t, b.srv, b.token, "my_notifications", map[string]any{"all": true, "author": "bot-reader"}); !ok || !strings.Contains(text, "the last blocking task") {
		t.Errorf("the wake-up is gone: %s", text)
	}

	all := string(b.admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", b.mine), nil, 200))
	for _, w := range []string{b.key(t, b.theirs), "walrus first", "walrus second"} {
		if !strings.Contains(all, w) {
			t.Errorf("who sees everything lacks %q: %s", w, all)
		}
	}
}

func TestBlockerEntriesWrittenAsTextFollowTheReader(t *testing.T) {
	b := newBlockerReader(t)
	hidden, hidden2, seen := b.key(t, b.theirs), b.key(t, b.theirs2), b.key(t, b.visible)
	num := func(id int64) string { return fmt.Sprintf("#%d", id) }
	stored := []string{
		"Блокеров не осталось: последний, " + num(b.theirs) + ", закрыт. Статус не менялся — переведите сами.",
		"Блокеров не осталось: последний, " + hidden + " «walrus first», закрыт. Статус не менялся — переведите сами.",
		"Unblocked: " + hidden + " walrus first is Done",
		"Блокер " + num(b.theirs) + " закрыт; ещё открыты: " + num(b.theirs2) + ", " + num(b.visible),
		"Блокер " + hidden + " «walrus first» закрыт; ещё открыты: " + hidden2 + " «walrus second», " + seen + " «plain blocker»",
		"Блокер " + seen + " «plain blocker» закрыт; ещё открыты: " + hidden + " «walrus first»",
		"Блокер " + num(b.theirs) + " снова открыт",
		"Блокер " + hidden + " «walrus first» снова открыт",
		"Блокер " + seen + " «plain blocker» снова открыт",
	}
	for i, text := range stored {
		if _, err := b.st.DB.Exec(fmt.Sprintf(`INSERT INTO entries(task_id, kind, author, text, at) VALUES (%d, 'event', 'test', '%s', '2026-05-01T12:00:%02d.000Z')`,
			b.mine, text, i)); err != nil {
			t.Fatal(err)
		}
	}
	var card struct {
		Log []struct{ Author, Text string }
	}
	store.Must(t, json.Unmarshal(b.session.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", b.mine), nil, 200), &card))
	var got []string
	for _, e := range card.Log {
		if e.Author == "test" && !strings.HasPrefix(e.Text, "Link ") && !strings.HasPrefix(e.Text, "Created") {
			got = append(got, e.Text)
		}
	}
	want := []string{
		"Unblocked: the last blocking task is closed",
		"Unblocked: the last blocking task is closed",
		"Unblocked: the last blocking task is closed",
		"A blocking task is closed; still open: " + seen + " «plain blocker», other tasks",
		"A blocking task is closed; still open: " + seen + " «plain blocker», other tasks",
		"Blocker " + seen + " «plain blocker» closed; still open: other tasks",
		"A blocking task is open again",
		"A blocking task is open again",
		stored[8],
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	b.check(t)
}

// the journal lines about blockers, as the reader gets them
func (b blockerReader) blockerLines(t *testing.T) string {
	t.Helper()
	var card struct {
		Log []struct{ Text string }
	}
	store.Must(t, json.Unmarshal(b.session.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", b.mine), nil, 200), &card))
	var out []string
	for _, e := range card.Log {
		if strings.HasPrefix(e.Text, "Unblocked") || strings.HasPrefix(e.Text, "Blocker ") || strings.HasPrefix(e.Text, "A blocking") {
			out = append(out, e.Text)
		}
	}
	return strings.Join(out, "\n")
}

func TestBlockerEntriesFollowTheBlocker(t *testing.T) {
	move := func(t *testing.T, b blockerReader, id int64, project string) {
		t.Helper()
		b.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"project": project}, 200)
	}
	written := func(t *testing.T, b blockerReader, closed int64) {
		t.Helper()
		for _, id := range []int64{b.theirs, b.theirs2, b.visible} {
			if id != closed {
				b.status(t, id, "done")
			}
		}
		b.status(t, closed, "done")
		b.status(t, closed, "todo")
		b.status(t, closed, "done")
	}
	same := func(t *testing.T, got string, want ...string) {
		t.Helper()
		lines := strings.Split(got, "\n")
		if len(lines) < len(want) {
			t.Fatalf("got:\n%s", got)
		}
		tail := lines[len(lines)-len(want):]
		if strings.Join(tail, "\n") != strings.Join(want, "\n") {
			t.Errorf("got:\n%s\nwant:\n%s", strings.Join(tail, "\n"), strings.Join(want, "\n"))
		}
	}
	named := func(key, title string) []string {
		return []string{"Unblocked: " + key + " " + title + " is Done",
			"Blocker " + key + " «" + title + "» reopened", "Unblocked: " + key + " " + title + " is Done"}
	}
	neutral := []string{"Unblocked: the last blocking task is closed", "A blocking task is open again", "Unblocked: the last blocking task is closed"}

	t.Run("the prefix changes", func(t *testing.T) {
		b := newBlockerReader(t)
		written(t, b, b.visible)
		was := b.key(t, b.visible)
		same(t, b.blockerLines(t), named(was, "plain blocker")...)
		prefix := "NEW"
		_, err := b.st.UpdateProject(context.Background(), "infra", store.ProjectInput{Prefix: &prefix, Author: "test"})
		store.Must(t, err)
		same(t, b.blockerLines(t), named(b.key(t, b.visible), "plain blocker")...)
		if got := b.blockerLines(t); strings.Contains(got, was) {
			t.Errorf("the old key stays:\n%s", got)
		}
	})
	t.Run("moved out of sight and back", func(t *testing.T) {
		b := newBlockerReader(t)
		written(t, b, b.visible)
		move(t, b, b.visible, "zebra")
		same(t, b.blockerLines(t), neutral...)
		move(t, b, b.visible, "infra")
		same(t, b.blockerLines(t), named(b.key(t, b.visible), "plain blocker")...)
	})
	t.Run("moved into sight", func(t *testing.T) {
		b := newBlockerReader(t)
		written(t, b, b.theirs)
		was := b.key(t, b.theirs)
		same(t, b.blockerLines(t), neutral...)
		move(t, b, b.theirs, "infra")
		got := b.blockerLines(t)
		same(t, got, named(b.key(t, b.theirs), "walrus first")...)
		if strings.Contains(got, was) {
			t.Errorf("the old key stays:\n%s", got)
		}
	})
	t.Run("deleted", func(t *testing.T) {
		b := newBlockerReader(t)
		written(t, b, b.visible)
		_, err := b.st.DB.Exec(fmt.Sprintf(`DELETE FROM tasks WHERE id = %d`, b.visible))
		store.Must(t, err)
		same(t, b.blockerLines(t), neutral...)
	})
}
