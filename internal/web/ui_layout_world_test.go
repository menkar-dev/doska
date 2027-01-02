//go:build ui

package web

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Names as long as the board allows: a title of 200 characters; sprint, label and status of 60; person and
// project of 80.
const (
	longEpicEN  = "Vaccination reminders for every pet: by text message, by e-mail and by a call from the front desk"
	longEpicRU  = "Напоминания о прививках каждому питомцу: сообщением, письмом и звонком из регистратуры клиники"
	longTaskEN  = "The owner of two cats and a very old dog gets three separate reminders on the same morning, thinks it is spam, unsubscribes from all of them and then misses the yearly vaccination of every one of them"
	longTaskRU  = "Владелец двух кошек и очень старой собаки получает три отдельных напоминания в одно утро, принимает их за рассылку, отписывается от всех сразу и потом пропускает ежегодную прививку каждого из троих"
	longWord    = "reminder_delivery_configuration_property_without_a_single_space_in_it_anywhere"
	longPerson  = "Konstantin Konstantinopolsky-Zadunaisky, the surgeon of the northern clinic"
	longLabel   = "needs-a-second-opinion-from-the-clinic"
	longSprint  = "Sprint 12: reminders by text, e-mail and a front desk call"
	longProject = "Thistlepaw veterinary clinics of the northern district: the reminders team"
	longColumn  = "Waiting for the stalls to arrive from the northern warehouse"
)

// What Markdown can do to the width of a page.
const longText = `Three reminders in one morning look like spam: the owner unsubscribes and the pets miss their vaccines.

| Pet | Vaccine | Due | Channel | Sent at | Result | Note of the front desk |
|---|---|---|---|---|---|---|
| Murka, cat | Rabies | 2031-01-12 | text message | 08:00 | delivered | the owner asked not to call before noon |
| Barsik, cat | Rabies | 2031-01-12 | e-mail | 08:00 | opened | |
| Polkan, dog | Leptospirosis | 2031-01-14 | call from the front desk | 08:05 | no answer | call again after lunch |

` + "```" + `
POST https://clinic.example/api/v1/reminders/batch?owner=4711&pets=murka,barsik,polkan&channels=sms,email,call&window=morning&dedupe=false
` + "```" + `

The rule is described at https://clinic.example/help/reminders/how-the-morning-batch-is-built-and-why-it-sends-one-message-per-pet-and-not-one-per-owner and in ` + "`reminder_delivery_configuration_property_without_a_single_space`" + `.

1. Merge the reminders of one owner into one message
   - one line per pet, the nearest date first
   - **never** more than one message a day
2. Напоминание на русском языке: «Мурке и Барсику пора на прививку от бешенства, Полкану — от лептоспироза»

   | Pet | Address of the page with the result of the analysis |
   |---|---|
   | Polkan | https://clinic.example/results/2031/01/14/leptospirosis-antibodies-of-polkan |

998. Number the letters
     - [x] in *one* row
       - [ ] and ~~never~~ always in _the order of the day_, see reminder_delivery_configuration_property_without_a_single_space
         1. by the clock
            - [x] of the clinic
              - and not of the owner

> The owner asked:
>
> - one letter
>   - with every pet in it
> > and no calls before noon
` + "> ```\n> dedupe=false&pets=murka,barsik,polkan&channels=sms,email,call&window=morning&owner=4711&force=true\n> ```\n"

type layoutWorld struct {
	Demo, Long, Simple string
	Blank              string // a project with nothing in it
	Active, Closed     int64
	Issue, Rich        int64 // an issue of the demo with history, and the one with every long thing
	Card               int64 // of the simple board
}

// Installs the demo project and finds its running sprint and last closed one.
func (u *U) layoutDemo() (project string, active, closed int64) {
	var demo service.DemoDTO
	u.api("POST", "/api/v1/demo", map[string]any{}, &demo)
	var sprints struct {
		Items []*service.SprintDTO `json:"items"`
	}
	u.api("GET", "/api/v1/sprints?closed=1&limit=100", nil, &sprints)
	for _, sp := range sprints.Items {
		switch sp.State {
		case "active":
			active = sp.ID
		case "closed":
			closed = sp.ID
		}
	}
	if active == 0 || closed == 0 {
		u.Fatalf("the demo has no running or no closed sprint among its %d", len(sprints.Items))
	}
	return demo.Project, active, closed
}

// The demo project plus what it is too tidy for: names at their limits, a column over its limit, blocked and
// overdue cards, an empty column, wide Markdown and a simple project.
func (u *U) layoutWorld() *layoutWorld {
	w := &layoutWorld{Long: "north", Simple: "fair", Blank: "blank"}
	// First: beside another project the demo does not start its sprint.
	w.Demo, w.Active, w.Closed = u.layoutDemo()
	u.project(w.Blank, "Blank")
	// One sprint runs at a time, so the long name goes to the demo's.
	u.api("PATCH", "/api/v1/sprints/"+id(w.Active), map[string]any{"name": longSprint}, nil)
	var hit struct {
		Items []*service.TaskDTO `json:"items"`
	}
	u.api("GET", `/api/v1/search?jql=`+url.QueryEscape(`title ~ "Two cats, one slot"`), nil, &hit)
	if len(hit.Items) != 1 {
		u.Fatalf("the issue of the demo: %d found", len(hit.Items))
	}
	w.Issue = hit.Items[0].ID
	if _, err := u.st.CreateUser(context.Background(), store.UserInput{Username: "konstantin", Name: longPerson, Password: "konstantin-password-1"}); err != nil {
		u.Fatalf("the person: %v", err)
	}

	// From today, like the demo's, so the timeline looks the same on any day.
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format(store.DateLayout) }
	// The demo process is walked step by step.
	path := map[string][]string{"in_progress": {"in_progress"}, "review": {"in_progress", "review"}, "qa": {"in_progress", "review", "qa"},
		"done": {"in_progress", "review", "qa", "done"}, "waiting_owner": {"waiting_owner"}}
	add := func(title, status string, extra map[string]any) int64 {
		m := map[string]any{"sprint": id(w.Active), "estimate": 3}
		for k, v := range extra {
			m[k] = v
		}
		t := u.task(w.Demo, title, m)
		for _, st := range path[status] {
			u.patch(t.ID, map[string]any{"status": st, "ack_warnings": true})
		}
		return t.ID
	}
	epic := u.task(w.Demo, longEpicEN, map[string]any{"type": "epic"}).ID
	epicRU := u.task(w.Demo, longEpicRU, map[string]any{"type": "epic"}).ID
	blocker := add(longTaskRU, "ready", map[string]any{"parent": epicRU, "priority": "P0"})
	w.Rich = add(longTaskEN, "in_progress", map[string]any{"parent": epic, "assignee": "konstantin", "priority": "P0", "description": longText,
		"tags": []string{longLabel, "api", "ui"}, "create_labels": true, "due": day(-30), "blocked_by": []int64{blocker}})
	u.api("POST", fmt.Sprintf("/api/v1/issues/%d/comments", w.Rich), map[string]any{"text": longText}, nil)
	add(longWord, "in_progress", map[string]any{"parent": epic, "tags": []string{longLabel}, "due": day(60)})
	for _, st := range []string{"review", "review", "qa", "waiting_owner", "done"} {
		add(longTaskEN, st, map[string]any{"parent": epicRU, "assignee": "konstantin", "tags": []string{"payments", longLabel}})
	}
	for i := 0; i < 2; i++ {
		u.task(w.Demo, longTaskRU, map[string]any{"parent": epic, "estimate": 5, "tags": []string{longLabel}, "assignee": "konstantin"})
	}

	one := 1
	wf := u.workflow("Long names", []workflow.WStatus{
		{Key: "todo", Label: "Backlog", Category: "backlog", Color: "#868e96"},
		{Key: "ready", Label: "Agreed with the clinic and waiting for a developer to start", Category: "active", Color: "#5c7080", Queue: true},
		{Key: "doing", Label: "In progress on the machine of the developer, not pushed yet", Category: "active", Color: "#3b5bdb", WIP: &one},
		{Key: "review", Label: "Ожидает проверки кода вторым разработчиком и ветеринаром", Category: "active", Color: "#1098ad"},
		{Key: "owner", Label: "Waiting for the answer of the owner of the clinic by e-mail", Category: "waiting", Color: "#b54708", WaitsOwner: true},
		{Key: "device", Label: "Waiting for a device", Category: "waiting", Color: "#7048e8"},
		{Key: "done", Label: "Done", Category: "done", Color: "#2b8a3e"},
		{Key: "cancelled", Label: "Won't Do", Category: "cancelled", Color: "#adb5bd"},
	}, nil)
	u.projectWithWorkflow(w.Long, longProject, wf)
	le := u.task(w.Long, longEpicEN, map[string]any{"type": "epic"}).ID
	for i, st := range []string{"ready", "doing", "doing", "doing", "review", "owner", "done"} {
		u.task(w.Long, []string{longTaskEN, longTaskRU, longWord}[i%3], map[string]any{"status": st, "estimate": 2, "parent": le,
			"assignee": []string{"konstantin", "", "maya"}[i%3]})
	}
	u.task(w.Long, "Short one", map[string]any{"status": "ready"})

	u.simpleProject(w.Simple, "Winter fair of the northern district")
	if code, b := u.apiStatus("POST", "/api/v1/projects/"+w.Simple+"/columns", map[string]any{"label": longColumn}); code/100 != 2 {
		u.Errorf("the long column: %d %s", code, b)
	}
	u.task(w.Simple, longTaskEN, map[string]any{"assignee": "konstantin"})
	u.task(w.Simple, longTaskRU, nil)
	w.Card = u.task(w.Simple, "Stage lights", map[string]any{"description": longText, "due": day(12), "assignee": "konstantin"}).ID
	u.task(w.Simple, longWord, nil)
	return w
}
