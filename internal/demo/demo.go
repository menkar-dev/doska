// Package demo — демо-проект «Brambletail Vet»: выдуманные данные из demo.json и разворот их в конкретную историю
// с датами от дня установки. SQL здесь нет: строки пишет internal/store.
package demo

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

//go:embed demo.json
var raw []byte

//go:embed double-booking.png
var screenshot []byte

// OwnerRef — «владелец доски» в файле: подставляется при установке.
const OwnerRef = "@owner"

const (
	sprintDays  = 14
	currentDay  = 8 // каким днём идущего спринта приходится день установки
	dayLayout   = "2006-01-02"
	defaultFrom = "maya"
)

type (
	Project struct {
		Key    string `json:"key"`
		Name   string `json:"name"`
		Prefix string `json:"prefix"`
		Color  string `json:"color"`
	}
	Status struct {
		Key        string `json:"key"`
		Label      string `json:"label"`
		Color      string `json:"color"`
		Category   string `json:"category"`
		WIP        int    `json:"wip"`
		Queue      bool   `json:"queue"`
		WaitsOwner bool   `json:"waits_owner"`
	}
	Workflow struct {
		Name        string              `json:"name"`
		Statuses    []Status            `json:"statuses"`
		Transitions map[string][]string `json:"transitions"`
	}
	User struct {
		Name  string `json:"name"`
		Kind  string `json:"kind"`
		Title string `json:"title"`
	}
	Label struct {
		Key   string `json:"key"`
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	Filter struct {
		Name   string `json:"name"`
		JQL    string `json:"jql"` // {project} — ключ установленного проекта
		Author string `json:"author"`
	}
	versionSrc struct {
		Ref         string `json:"ref"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Start       int    `json:"start"`
		Release     int    `json:"release"`
		Released    bool   `json:"released"`
	}
	sprintSrc struct {
		Name     string `json:"name"`
		Goal     string `json:"goal"`
		Capacity int    `json:"capacity"`
	}
	taskSrc struct {
		Ref      string   `json:"ref"`
		Type     string   `json:"type"`
		Title    string   `json:"title"`
		Desc     string   `json:"desc"`
		Epic     string   `json:"epic"`
		Parent   string   `json:"parent"`
		Points   int      `json:"points"`
		Pri      *int     `json:"pri"`
		Who      string   `json:"who"`
		Labels   []string `json:"labels"`
		Sprints  []int    `json:"sprints"`
		Added    int      `json:"added"` // день первого спринта, когда задачу добавили посреди него
		Work     []int    `json:"work"`  // [начало в первом спринте, готово в последнем]; второго нет — не готова
		Status   string   `json:"status"`
		Version  string   `json:"v"`
		Age      int      `json:"age"`
		Due      *int     `json:"due"`
		Starts   *int     `json:"starts"`
		DoD      *int     `json:"dod"` // сколько пунктов чек-листа отмечено
		Attach   string   `json:"attach"`
		Reporter string   `json:"by"`
	}
	noteSrc struct {
		Task    string `json:"task"`
		Who     string `json:"who"`
		Sprint  int    `json:"sprint"`
		Day     int    `json:"day"`
		Minutes int    `json:"minutes"`
		Text    string `json:"text"`
	}
	linkSrc struct {
		Kind string `json:"kind"`
		From string `json:"from"`
		To   string `json:"to"`
	}
	file struct {
		Project    Project      `json:"project"`
		Workflow   Workflow     `json:"workflow"`
		Users      []User       `json:"users"`
		Labels     []Label      `json:"labels"`
		Versions   []versionSrc `json:"versions"`
		Sprints    []sprintSrc  `json:"sprints"`
		Checklists struct {
			Mode string   `json:"mode"`
			DoD  []string `json:"dod"`
		} `json:"checklists"`
		Tasks    []taskSrc `json:"tasks"`
		Comments []noteSrc `json:"comments"`
		Links    []linkSrc `json:"links"`
		Worklog  []noteSrc `json:"worklog"`
		Filters  []Filter  `json:"filters"`
	}
)

// Виды записей истории задачи.
const (
	EvCreated = "created"
	EvStatus  = "status" // From → To: ключи статусов
	EvSprint  = "sprint" // FromSprint → ToSprint: номера спринтов (0 — не был)
	EvComment = "comment"
	EvAttach  = "attach"
)

type Entry struct {
	Kind, Author, From, To, Text string
	FromSprint, ToSprint         int
	At                           time.Time
}

type CheckItem struct {
	Text string
	Done bool
}

type Task struct {
	Ref, Type, Title, Desc, Assignee, Status, Version, Parent, Attach string
	Priority, Points, Sprint                                          int
	Labels                                                            []string
	Created, Updated, Done                                            time.Time
	Due, Start                                                        string
	DoD                                                               []CheckItem
	Entries                                                           []Entry
}

type Version struct {
	Ref, Name, Description string
	Start, Release         string
	ReleasedAt             time.Time
}

type BurnDay struct {
	Day              string
	Scope, Remaining int
}

type Member struct {
	Ref, Category string
	Points        int
}

type Sprint struct {
	Name, Goal         string
	Capacity           int
	Closed             bool
	Start, End         string
	Started, Completed time.Time
	Committed, Scope   int
	Burndown           []BurnDay
	Members            []Member
}

type FlowRow struct {
	Day, Category string
	Tasks, Points int
}

type Worklog struct {
	Ref, Who, Day, Text string
	Minutes             int
	At                  time.Time
}

type Link struct {
	Kind, From, To string
}

type Attachment struct {
	Name, Mime string
	Data       []byte
}

// Set — демо, развёрнутое на конкретный день.
type Set struct {
	Project       Project
	Workflow      Workflow
	Users         []User
	Labels        []Label
	Filters       []Filter
	ChecklistMode string
	Versions      []Version
	Sprints       []Sprint
	Tasks         []Task // родитель всегда раньше потомков
	Links         []Link
	Worklogs      []Worklog
	Flow          []FlowRow
	Attachments   map[string]Attachment
}

func load() (file, error) {
	var f file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return f, fmt.Errorf("demo.json: %w", err)
	}
	return f, nil
}

type builder struct {
	f     file
	now   time.Time
	today time.Time // полночь
	cats  map[string]Status
}

// day — дата через offset дней от сегодня.
func (b *builder) day(offset int) time.Time { return b.today.AddDate(0, 0, offset) }

// sprintStart — первый день спринта n (с 1); идущий — последний в файле.
func (b *builder) sprintStart(n int) time.Time {
	return b.day(-currentDay - (len(b.f.Sprints)-n)*sprintDays)
}

// at — момент в часы дня d, но не в будущем: сегодняшние события не опережают установку.
func (b *builder) at(d time.Time, hour, minute int) time.Time {
	t := time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, d.Location())
	if last := b.now.Add(-time.Minute); t.After(last) {
		return last
	}
	return t
}

func (b *builder) inSprint(n, day, hour, minute int) time.Time {
	return b.at(b.sprintStart(n).AddDate(0, 0, day), hour, minute)
}

// Build разворачивает demo.json так, что день now — день currentDay идущего спринта.
func Build(now time.Time) (*Set, error) {
	f, err := load()
	if err != nil {
		return nil, err
	}
	y, m, d := now.Date()
	b := &builder{f: f, now: now, today: time.Date(y, m, d, 0, 0, 0, 0, now.Location()), cats: map[string]Status{}}
	for _, s := range f.Workflow.Statuses {
		b.cats[s.Key] = s
	}
	out := &Set{Project: f.Project, Workflow: f.Workflow, Users: f.Users, Labels: f.Labels, Filters: f.Filters,
		ChecklistMode: f.Checklists.Mode, Attachments: map[string]Attachment{
			"double-booking.png": {Name: "double-booking.png", Mime: "image/png", Data: screenshot}}}
	for _, v := range f.Versions {
		nv := Version{Ref: v.Ref, Name: v.Name, Description: v.Description,
			Start: b.day(v.Start).Format(dayLayout), Release: b.day(v.Release).Format(dayLayout)}
		if v.Released {
			nv.ReleasedAt = b.at(b.day(v.Release), 17, 0)
		}
		out.Versions = append(out.Versions, nv)
	}
	refs := map[string]int{}
	for i, src := range f.Tasks {
		t, err := b.task(i, src)
		if err != nil {
			return nil, err
		}
		if _, dup := refs[src.Ref]; dup {
			return nil, fmt.Errorf("demo.json: %s: repeated ref", src.Ref)
		}
		if t.Parent != "" {
			if _, ok := refs[t.Parent]; !ok {
				return nil, fmt.Errorf("demo.json: %s: parent %s must come earlier", src.Ref, t.Parent)
			}
		}
		refs[src.Ref] = len(out.Tasks)
		out.Tasks = append(out.Tasks, t)
	}
	for _, c := range f.Comments {
		i, ok := refs[c.Task]
		if !ok || c.Sprint < 1 || c.Sprint > len(f.Sprints) {
			return nil, fmt.Errorf("demo.json: comment on %s: unknown task or sprint", c.Task)
		}
		t := &out.Tasks[i]
		at := b.inSprint(c.Sprint, c.Day, 15, i%50)
		if at.Before(t.Created) {
			at = t.Created
		}
		t.Entries = append(t.Entries, Entry{Kind: EvComment, Author: c.Who, Text: c.Text, At: at})
		if at.After(t.Updated) {
			t.Updated = at
		}
	}
	for i := range out.Tasks {
		slices.SortStableFunc(out.Tasks[i].Entries, func(x, y Entry) int { return x.At.Compare(y.At) })
	}
	for _, w := range f.Worklog {
		if _, ok := refs[w.Task]; !ok {
			return nil, fmt.Errorf("demo.json: worklog on unknown task %s", w.Task)
		}
		at := b.inSprint(w.Sprint, w.Day, 17, 0)
		out.Worklogs = append(out.Worklogs, Worklog{Ref: w.Task, Who: w.Who, Minutes: w.Minutes, Text: w.Text,
			Day: at.Format(dayLayout), At: at})
	}
	for _, t := range out.Tasks {
		if t.Parent != "" {
			out.Links = append(out.Links, Link{Kind: "parent", From: t.Parent, To: t.Ref})
		}
	}
	for _, l := range f.Links {
		_, a := refs[l.From]
		_, z := refs[l.To]
		if !a || !z {
			return nil, fmt.Errorf("demo.json: link %s → %s: unknown task", l.From, l.To)
		}
		out.Links = append(out.Links, Link(l))
	}
	b.sprints(out)
	b.flow(out)
	return out, nil
}

func (b *builder) task(i int, src taskSrc) (Task, error) {
	t := Task{Ref: src.Ref, Type: src.Type, Title: src.Title, Desc: src.Desc, Assignee: src.Who, Version: src.Version,
		Points: src.Points, Priority: 2, Labels: src.Labels, Parent: src.Parent, Attach: src.Attach}
	if t.Type == "" {
		t.Type = "task"
	}
	if t.Parent == "" {
		t.Parent = src.Epic
	}
	if src.Pri != nil {
		t.Priority = *src.Pri
	}
	author := src.Reporter
	if author == "" {
		author = defaultFrom
	}
	if src.Due != nil {
		t.Due = b.day(*src.Due).Format(dayLayout)
	}
	if src.Starts != nil {
		t.Start = b.day(*src.Starts).Format(dayLayout)
	}
	status := "todo"
	step := func(to, by string, at time.Time) {
		if n := len(t.Entries); n > 0 && at.Before(t.Entries[n-1].At) {
			at = t.Entries[n-1].At
		}
		t.Entries = append(t.Entries, Entry{Kind: EvStatus, From: status, To: to, Author: by, At: at})
		status = to
	}
	worker := src.Who
	if worker == "" {
		worker = author
	}
	sprinted := len(src.Sprints) > 0
	switch {
	case t.Type == "epic":
		if src.Starts == nil || src.Due == nil {
			return t, fmt.Errorf("demo.json: %s: an epic needs starts and due", src.Ref)
		}
		t.Created = b.at(b.sprintStart(1).AddDate(0, 0, -4), 10, i%50)
	case !sprinted:
		t.Created = b.at(b.day(-src.Age), 11, i%50)
	case src.Added > 0:
		t.Created = b.inSprint(src.Sprints[0], src.Added, 9, i%50)
	default:
		t.Created = b.at(b.sprintStart(src.Sprints[0]).AddDate(0, 0, -(3+i%9)), 10, i%50)
	}
	t.Entries = []Entry{{Kind: EvCreated, To: "todo", Author: author, At: t.Created}}

	switch {
	case t.Type == "epic":
		if *src.Starts <= 0 {
			step("ready", author, b.at(b.day(*src.Starts), 9, 0))
			step("in_progress", worker, b.at(b.day(*src.Starts), 9, 30))
		}
		if src.Status == "done" {
			step("review", worker, b.at(b.day(*src.Due), 10, 0))
			step("qa", "sage-review", b.at(b.day(*src.Due), 12, 0))
			step("done", "echo-qa", b.at(b.day(*src.Due), 16, 0))
		}
	case sprinted:
		for _, n := range src.Sprints {
			if n < 1 || n > len(b.f.Sprints) {
				return t, fmt.Errorf("demo.json: %s: no sprint %d", src.Ref, n)
			}
		}
		first, last := src.Sprints[0], src.Sprints[len(src.Sprints)-1]
		t.Sprint = last
		joined := b.inSprint(first, src.Added, 9, 5+i%50)
		if joined.Before(t.Created) {
			joined = t.Created
		}
		t.Entries = append(t.Entries, Entry{Kind: EvSprint, ToSprint: first, Author: author, At: joined})
		step("ready", author, joined)
		var events []Entry // переносы в следующий спринт встают в историю по времени
		for k := 1; k < len(src.Sprints); k++ {
			events = append(events, Entry{Kind: EvSprint, FromSprint: src.Sprints[k-1], ToSprint: src.Sprints[k],
				Author: defaultFrom, At: b.inSprint(src.Sprints[k-1], sprintDays-1, 18, 0)})
		}
		switch {
		case src.Status == "cancelled" && len(src.Work) == 1:
			step("cancelled", author, b.inSprint(first, src.Work[0], 12, i%50))
		case len(src.Work) == 2:
			from := b.sprintStart(first).AddDate(0, 0, src.Work[0])
			to := b.sprintStart(last).AddDate(0, 0, src.Work[1])
			days := int(to.Sub(from).Hours()+12) / 24
			part := func(k, hour int) time.Time { return b.at(from.AddDate(0, 0, days*k/4), hour, i%50) }
			step("in_progress", worker, part(0, 10))
			step("review", worker, part(2, 12))
			step("qa", "sage-review", part(3, 14))
			step("done", "echo-qa", part(4, 16))
		case len(src.Work) == 1:
			d := src.Work[0]
			step("in_progress", worker, b.inSprint(first, d, 10, i%50))
			switch src.Status {
			case "review", "qa":
				step("review", worker, b.inSprint(first, d+1, 12, i%50))
				if src.Status == "qa" {
					step("qa", "sage-review", b.inSprint(first, d+2, 11, i%50))
				}
			case "waiting_owner", "waiting_device":
				step(src.Status, worker, b.inSprint(first, d+1, 13, i%50))
			}
		case src.Status != "" && src.Status != "ready":
			return t, fmt.Errorf("demo.json: %s: status %s needs work", src.Ref, src.Status)
		}
		t.Entries = append(t.Entries, events...)
		slices.SortStableFunc(t.Entries, func(x, y Entry) int { return x.At.Compare(y.At) })
	case src.Status != "" && src.Status != "todo":
		return t, fmt.Errorf("demo.json: %s: a task outside sprints stays in the backlog", src.Ref)
	}
	t.Status = status
	if _, ok := b.cats[status]; !ok {
		return t, fmt.Errorf("demo.json: %s: unknown status %s", src.Ref, status)
	}
	last := t.Entries[len(t.Entries)-1].At
	t.Updated = last
	if b.cats[status].Category == "done" {
		t.Done = last
	}
	if src.DoD != nil {
		for k, text := range b.f.Checklists.DoD {
			t.DoD = append(t.DoD, CheckItem{Text: text, Done: k < *src.DoD})
		}
	}
	if t.Attach != "" {
		t.Entries = append(t.Entries, Entry{Kind: EvAttach, Author: "echo-qa", Text: t.Attach, At: t.Created})
		slices.SortStableFunc(t.Entries, func(x, y Entry) int { return x.At.Compare(y.At) })
	}
	return t, nil
}

// statusAt — статус задачи на момент at; "" — ещё не заведена.
func statusAt(t Task, at time.Time) string {
	s := ""
	for _, e := range t.Entries {
		if e.At.After(at) {
			break
		}
		if e.Kind == EvCreated || e.Kind == EvStatus {
			s = e.To
		}
	}
	return s
}

func endOfDay(d time.Time) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 0, d.Location())
}

func (b *builder) sprints(out *Set) {
	for i, s := range b.f.Sprints {
		n := i + 1
		start := b.sprintStart(n)
		sp := Sprint{Name: s.Name, Goal: s.Goal, Capacity: s.Capacity, Closed: n < len(b.f.Sprints),
			Start: start.Format(dayLayout), End: start.AddDate(0, 0, sprintDays-1).Format(dayLayout), Started: b.at(start, 9, 0)}
		days := currentDay // сегодняшнюю точку идущего спринта снимает сама запись
		if sp.Closed {
			sp.Completed, days = b.inSprint(n, sprintDays-1, 18, 0), sprintDays
		}
		type member struct {
			t      Task
			joined time.Time
		}
		var ms []member
		for k, src := range b.f.Tasks {
			if !slices.Contains(src.Sprints, n) {
				continue
			}
			joined := sp.Started
			if src.Sprints[0] == n && src.Added > 0 {
				joined = b.inSprint(n, src.Added, 9, 5+k%50)
			}
			ms = append(ms, member{out.Tasks[k], joined})
		}
		end := sp.Completed
		if !sp.Closed {
			end = b.now
		}
		for _, m := range ms {
			cat := b.cats[statusAt(m.t, end)].Category
			sp.Members = append(sp.Members, Member{Ref: m.t.Ref, Category: cat, Points: m.t.Points})
			if cat != "cancelled" {
				sp.Scope += m.t.Points
				if !m.joined.After(sp.Started) {
					sp.Committed += m.t.Points
				}
			}
		}
		for d := range days {
			day := start.AddDate(0, 0, d)
			p := BurnDay{Day: day.Format(dayLayout)}
			eod := endOfDay(day)
			for _, m := range ms {
				if m.joined.After(eod) {
					continue
				}
				switch b.cats[statusAt(m.t, eod)].Category {
				case "cancelled":
				case "done":
					p.Scope += m.t.Points
				default:
					p.Scope += m.t.Points
					p.Remaining += m.t.Points
				}
			}
			sp.Burndown = append(sp.Burndown, p)
		}
		out.Sprints = append(out.Sprints, sp)
	}
}

// flow — дневные срезы cumulative flow до вчерашнего дня; сегодняшний снимает запись.
func (b *builder) flow(out *Set) {
	for d := b.sprintStart(1).AddDate(0, 0, -10); d.Before(b.today); d = d.AddDate(0, 0, 1) {
		eod := endOfDay(d)
		sum := map[string]*FlowRow{}
		var order []string
		for _, t := range out.Tasks {
			key := statusAt(t, eod)
			if key == "" {
				continue
			}
			s := b.cats[key]
			cat := s.Category
			if cat == "active" && s.Queue {
				cat = "queue"
			}
			r := sum[cat]
			if r == nil {
				r = &FlowRow{Day: d.Format(dayLayout), Category: cat}
				sum[cat] = r
				order = append(order, cat)
			}
			r.Tasks++
			r.Points += t.Points
		}
		for _, c := range order {
			out.Flow = append(out.Flow, *sum[c])
		}
	}
}
