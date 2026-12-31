package extdev

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

func trialFiles(rule, settings string) []extension.File {
	return []extension.File{
		{Name: "manifest.json", Text: `{"id":"note","name":"Note","version":"1.0.0","api":1` + settings + `}`},
		{Name: "main.lua", Text: "doska.rule.status(function(e)\n" + rule + "\nend)"},
	}
}

func trialEvent() map[string]any {
	return map[string]any{
		"who":  "secret-person",
		"from": map[string]any{"key": "in_progress", "label": "In progress", "category": "active"},
		"to":   map[string]any{"key": "checking", "label": "Checking \"it\"", "category": "active"},
		"issue": map[string]any{
			"key": "SECRET-7", "type": "bug", "title": "secret title", "description": "secret\ntext", "project": "secret", "priority": "P1",
			"assignee": "secret-person", "due": "2027-01-15", "start_date": "", "sprint": "secret sprint", "fix_version": "",
			"estimate": 5, "estimate_hours": 1.5, "labels": []any{"urgent"}, "blockers_open": 2,
			"fields":     map[string]any{"note": "secret note", "count": 3.0, "ready": true, "list": []any{"secret one"}},
			"checklists": map[string]any{"dor": []any{}, "dod": []any{map[string]any{"text": "secret check", "required": true, "done": false}}},
			"branches":   []any{"secret-branch"},
			"pulls":      []any{map[string]any{"number": 4, "title": "secret pull", "state": "open", "tests": "failed", "branch": "secret-branch"}},
		},
	}
}

// caught keeps the event that the board would ask about.
type caught struct{ events []*issue.RuleEvent }

func (c *caught) Ask(e *issue.RuleEvent) ([]issue.RuleAnswer, error) {
	c.events = append(c.events, e)
	return nil, nil
}
func (c *caught) Preview()          {}
func (c *caught) Created(int64)     {}
func (c *caught) Wants(string) bool { return true }

func trialAsk(t *testing.T, ev map[string]any, names ...string) []*issue.RuleEvent {
	t.Helper()
	status := func(key string) *workflow.WStatus {
		m := ev[key].(map[string]any)
		if text(m, "key") == "" {
			return nil
		}
		return &workflow.WStatus{Key: text(m, "key"), Label: text(m, "label"), Category: text(m, "category")}
	}
	from, to := status("from"), status("to")
	c := &Case{Board: &Board{Project: "secret"}, Who: text(ev, "who"), Issue: ev["issue"].(map[string]any)}
	if from != nil {
		c.From = from.Key
	}
	if names == nil {
		names = []string{"status"}
	}
	got := &caught{}
	for _, c.Event = range names {
		facts, change, err := c.facts()
		if err != nil {
			t.Fatal(err)
		}
		change.From, change.To = from, to
		if _, err := issue.Ask(t.Context(), facts, got, change); err != nil {
			t.Fatal(err)
		}
	}
	return got.events
}

func TestTrialBecomesATestWithoutNamesAndTexts(t *testing.T) {
	files := trialFiles(`print(e.issue.title)
if e.who ~= e.issue.assignee or e.issue.pulls[1].branch ~= e.issue.branches[1] or #e.issue.checklists.dod ~= 1 or doska.settings.person ~= e.who or doska.settings.hidden == "secret value" then return end
if e.issue.blockers_open == 2 and e.issue.fields.count == 3 and e.issue.fields.ready and e.to.label == 'Checking "it"' and doska.settings.place == "here" and doska.settings.many == 3 then return doska.refuse("no: " .. e.issue.title) end`,
		`,"settings":[{"key":"person","title":"P","type":"text"},{"key":"hidden","title":"H","type":"text"},{"key":"place","title":"L","type":"choice","options":["here","there"]},{"key":"many","title":"M","type":"number"}]`)
	stored := map[string]any{"person": "secret-person", "hidden": "a secret value", "place": "here", "many": 3.0}
	got, err := Try(files, trialAsk(t, trialEvent()), stored)
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer.Kind != "refuse" || got.Answer.Text != "no: secret title" || got.Answer.Printed != "secret title" || got.Differs {
		t.Errorf("the answer: %+v", got)
	}
	if strings.Contains(got.Test, "secret") || strings.Contains(got.Test, "SECRET") {
		t.Errorf("the test keeps what is private:\n%s", got.Test)
	}
	if !strings.Contains(got.Test, `text = "no: Made-up title"`) {
		t.Errorf("the text expected:\n%s", got.Test)
	}
	r, n, err := RunAll(t.Context(), append(files, extension.File{Name: "tests/trial.lua", Text: got.Test}))
	if err != nil || n != 1 || len(r) != 1 || !r[0].Passed {
		t.Errorf("the saved test: %+v %v\n%s", r, err, got.Test)
	}
}

func TestTrialSaysWhenTheReplacedTextMattered(t *testing.T) {
	got, err := Try(trialFiles(`if e.issue.title == "secret title" then return doska.warn("it is") end`, ""), trialAsk(t, trialEvent()), nil)
	if err != nil || got.Answer.Kind != "warn" || !got.Differs || !strings.Contains(got.Test, `want = "pass"`) {
		t.Errorf("%+v %v", got, err)
	}
}

func TestTrialOfABrokenRule(t *testing.T) {
	got, err := Try(trialFiles(`print("before") error("oh")`, ""), trialAsk(t, trialEvent()), nil)
	if err != nil || got.Answer.Kind != "broken" || got.Broken.Key == "" || got.Answer.Printed != "before" || !strings.Contains(got.Test, "say what it should answer") {
		t.Errorf("%+v %v", got, err)
	}
}

func TestTrialOfANewIssueIsATestOfOne(t *testing.T) {
	ev := trialEvent()
	ev["from"] = map[string]any{"key": "", "label": "", "category": "backlog"}
	files := trialFiles(`if e.from.key == "" then return doska.refuse("new") end`, "")
	got, err := Try(files, trialAsk(t, ev), nil)
	if err != nil || got.Answer.Kind != "refuse" || got.Test == "" || got.Differs {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestTrialAsksChecksWrittenAsTables(t *testing.T) {
	files := trialFiles("", `,"points":["validate"]`)
	files[1].Text = `doska.validate "sized" { event = "create", need = { pull_request = "merged" }, say = "Not ready: {title}" }
doska.validate "told" { event = { "create", "status" }, stop = true, answer = "warn", say = "Look again" }`
	ev := trialEvent()
	got, err := Try(files, trialAsk(t, ev), nil)
	if err != nil || got.Answer.Kind != "warn" || got.Answer.Text != "Look again" {
		t.Fatalf("a move: %+v %v", got, err)
	}
	ev["from"] = map[string]any{"key": ""}
	got, err = Try(files, trialAsk(t, ev, "create", "status"), nil)
	if err != nil || got.Answer.Kind != "refuse" || got.Answer.Text != "Not ready: secret title" || got.Event["event"] != "create" ||
		!strings.Contains(got.Test, `event = "create"`) || strings.Contains(got.Test, "secret") {
		t.Fatalf("a new issue: %+v %v", got, err)
	}
	r, n, err := RunAll(t.Context(), append(files, extension.File{Name: "tests/trial.lua", Text: got.Test}))
	if err != nil || n != 1 || !r[0].Passed {
		t.Errorf("the saved test: %+v %v\n%s", r, err, got.Test)
	}
	files[1].Text = `doska.validate "sprint" { event = "sprint.enter", stop = true, say = "x" }`
	if got, err := Try(files, trialAsk(t, trialEvent()), nil); err == nil {
		t.Errorf("a rule that is not asked: %+v", got)
	}
}
