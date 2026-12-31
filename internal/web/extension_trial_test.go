package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

func (e *extEnv) try(t *testing.T, who *sess, in map[string]any, code int) string {
	t.Helper()
	return string(who.want(t, "POST", "/api/v1/extensions/trial", in, code))
}

// everything a write of the board would touch
const boardTrace = `SELECT concat_ws('/', (SELECT count(*) FROM entries), (SELECT count(*) FROM notifications), (SELECT count(*) FROM extension_errors),
	(SELECT count(*) FROM extension_answers), (SELECT count(*) FROM usage_counters), (SELECT string_agg(e::text, ',') FROM extensions e),
	(SELECT md5(string_agg(t::text, ',' ORDER BY t.id)) FROM tasks t), (SELECT n FROM flow_rev))`

func (e *extEnv) trace(t *testing.T) (s string) {
	t.Helper()
	store.Must(t, e.st.DB.QueryRow(boardTrace).Scan(&s))
	return s
}

func TestTrialAnswersAboutARealIssueAndChangesNothing(t *testing.T) {
	e := newExtEnv(t)
	id := e.card(t, "a private title")
	files := edFiles("1.0.0", `print("asked", e.issue.title) if e.to.key == "qa" then error("oh") end return doska.warn(e.from.key .. " by " .. e.who)`, edCase)
	e.save(t, files, true, 201)
	e.owner.want(t, "PUT", "/api/v1/extensions/note", map[string]any{"version": e.seq(t, "1.0.0")}, 200)
	e.use(t, "note", "infra", false)

	before := e.trace(t)
	var r struct {
		Answer, Text, Printed, Test string
		MS                          float64
		Read                        struct{ Issue struct{ Title string } }
	}
	store.Must(t, json.Unmarshal([]byte(e.try(t, e.owner, map[string]any{"files": files, "issue": fmt.Sprint(id), "to": "review", "who": "sam"}, 200)), &r))
	if r.Answer != "warn" || r.Text != "todo by sam" || r.Printed != "asked\ta private title" || r.MS <= 0 || r.Read.Issue.Title != "a private title" {
		t.Errorf("the answer: %+v", r)
	}
	if r.Test == "" || strings.Contains(r.Test, "private") {
		t.Errorf("the test: %s", r.Test)
	}
	for range 6 { // more than turns a rule off
		if got := e.try(t, e.owner, map[string]any{"files": files, "issue": fmt.Sprint(id), "from": "in_progress", "to": "qa"}, 200); !strings.Contains(got, `"answer":"broken"`) || !strings.Contains(got, "oh") {
			t.Fatalf("a broken rule: %s", got)
		}
	}
	if got := e.try(t, e.owner, map[string]any{"files": files, "issue": fmt.Sprint(id), "to": "review", "new": true}, 200); !strings.Contains(got, `"text":"by `) {
		t.Errorf("as a new issue: %s", got)
	}
	e.try(t, e.owner, map[string]any{"files": files, "issue": fmt.Sprint(id), "to": "todo"}, 400)
	e.try(t, e.owner, map[string]any{"files": files, "issue": fmt.Sprint(id), "to": "nowhere"}, 400)
	e.try(t, e.owner, map[string]any{"files": files, "issue": "999999", "to": "review"}, 404)
	time.Sleep(700 * time.Millisecond) // longer than the answers wait to be written
	if after := e.trace(t); after != before {
		t.Errorf("a trial has left a trace:\n%s\n%s", before, after)
	}
	slip := edFiles("1.0.0", `return doska.refuse("x"`, edCase)
	if got := e.try(t, e.owner, map[string]any{"files": slip, "issue": fmt.Sprint(id), "to": "review"}, 200); !strings.Contains(got, `"problem":{"file":"main.lua"`) {
		t.Errorf("a slip: %s", got)
	}
	e.owner.want(t, "PUT", "/api/v1/projects/infra/mode", map[string]any{"mode": "simple"}, 200)
	if got := e.try(t, e.owner, map[string]any{"files": files, "issue": fmt.Sprint(id), "to": "review"}, 400); !strings.Contains(got, "simple mode") {
		t.Errorf("in the simple mode: %s", got)
	}
}

func TestTrialKeepsProjectsOutOfSight(t *testing.T) {
	e := newExtEnv(t)
	id := e.card(t, "x")
	blind := issue.WithPrincipal(context.Background(), &issue.Principal{UserID: 1, Name: "sam", Roles: map[string]string{"other": issue.RoleEditor}})
	none := func([]*issue.RuleEvent) error { t.Error("the rules are asked"); return nil }
	if err := issue.AskTrial(blind, e.st.ExtensionTrials(), issue.TrialMove{Task: id, To: "review", Who: "sam"}, none); err == nil || !strings.Contains(err.Error(), fmt.Sprint(id)) {
		t.Errorf("an issue of a project out of sight: %v", err)
	}
}

func TestLatestAnswersSayWhoAndWhatAndNoTexts(t *testing.T) {
	e := newExtEnv(t)
	id := e.card(t, "a private title")
	e.install(t, "note", "1.0.0", `if e.to.key == "review" then return doska.refuse("told: " .. e.issue.title) end if e.to.key == "qa" then error(e.issue.title) end`)
	e.use(t, "note", "infra", false)
	e.move(t, id, "in_progress", false, 200)
	e.move(t, id, "review", false, 400)
	e.move(t, id, "qa", false, 200)
	var d struct {
		Answers []struct {
			At, Who, Issue, From, To, Answer string
			MS                               float64
		}
	}
	store.Must(t, json.Unmarshal(e.owner.want(t, "GET", "/api/v1/extensions/note", nil, 200), &d))
	var got []string
	for _, a := range d.Answers {
		if a.At == "" || a.Who == "" || !strings.HasPrefix(a.Issue, "INF-") || a.MS <= 0 {
			t.Errorf("an answer: %+v", a)
		}
		got = append(got, a.From+">"+a.To+" "+a.Answer)
	}
	if s := strings.Join(got, ", "); s != "in_progress>qa broken, in_progress>review refuse, todo>in_progress pass" {
		t.Errorf("the answers: %s", s)
	}
	if n := e.count(t, `SELECT count(*) FROM extension_answers a WHERE a::text LIKE '%private%'`); n != 0 {
		t.Error("a text of the issue is stored")
	}
	page := string(e.owner.want(t, "GET", "/settings/extensions/note", nil, 200))
	if strings.Count(page, "data-trial-again") != 3 || !strings.Contains(page, `id="trial"`) {
		t.Error("the page has no answers to try again")
	}

	blind := issue.WithPrincipal(context.Background(), &issue.Principal{UserID: 1, Name: "sam", Roles: map[string]string{"other": issue.RoleViewer}})
	unseen, err := e.st.ExtensionAnswers().LatestExtensionAnswers(blind, "note", 1)
	if err != nil || len(unseen) != 1 || unseen[0].Key != "" || unseen[0].Project != "" {
		t.Errorf("an issue of a project out of sight: %+v %v", unseen, err)
	}

	// a preview is not an answer, and only the latest stay
	e.owner.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{id}, "status": "in_progress", "dry_run": true}, 200)
	time.Sleep(700 * time.Millisecond)
	if n := e.count(t, `SELECT count(*) FROM extension_answers`); n != 3 {
		t.Errorf("a preview is an answer: %d", n)
	}
	list := make([]issue.ExtensionAnswer, 60)
	for i := range list {
		list[i] = issue.ExtensionAnswer{Extension: "note", At: "2026-12-31 10:00:00", Who: "sam", Task: id, From: "a", To: fmt.Sprint(i), Kind: "pass"}
	}
	list = append(list, issue.ExtensionAnswer{Extension: "removed", At: "2026-12-31 10:00:00", Who: "sam", Kind: "pass"})
	store.Must(t, e.st.ExtensionAnswers().AddExtensionAnswers(context.Background(), list, 50))
	if n := e.count(t, `SELECT count(*) FROM extension_answers`); n != 50 {
		t.Errorf("%d answers are kept", n)
	}
	rows, err := e.st.ExtensionAnswers().LatestExtensionAnswers(context.Background(), "note", 1)
	if err != nil || len(rows) != 1 || rows[0].To != "59" {
		t.Errorf("the latest: %+v %v", rows, err)
	}
	e.owner.want(t, "DELETE", "/api/v1/extensions/note", nil, 200)
	if n := e.count(t, `SELECT count(*) FROM extension_answers`); n != 0 {
		t.Error("the answers outlive the extension")
	}
}

func TestAnswersThatCannotBeWrittenDoNotStopAMove(t *testing.T) {
	e := newExtEnv(t)
	id := e.card(t, "x")
	e.install(t, "note", "1.0.0", `return`)
	e.use(t, "note", "infra", true)
	_, err := e.st.DB.Exec(`DROP TABLE extension_answers`)
	store.Must(t, err)
	e.move(t, id, "in_progress", false, 200)
	time.Sleep(700 * time.Millisecond)
	e.move(t, id, "review", false, 200)
}
