package extension

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Said is a check in words, for the people of a project.
type Said struct {
	Name string // of the check
	When string
	Then string
}

// Speaker knows the words of one project.
type Speaker struct {
	Lang     string
	Workflow *workflow.Workflow // nil: statuses are named by their keys
	Settings []Setting
	Values   map[string]any // in effect
}

func (s *Speaker) tr(key string, args ...any) string {
	return i18n.Tr(s.Lang, "ext.w."+key, args...)
}

func (s *Speaker) list(items []string) string {
	return strings.Join(items[:max(len(items)-1, 0)], ", ") + map[bool]string{true: " " + s.tr("or") + " "}[len(items) > 1] +
		strings.Join(items[max(len(items)-1, 0):], "")
}

// value names what a word of the table refers to.
func (s *Speaker) value(v string) string {
	if v == luaapi.RefWho {
		return s.tr("who")
	}
	key, ok := strings.CutPrefix(v, luaapi.RefSetting)
	if !ok {
		return v
	}
	if now := s.shown(s.Values[key]); now != "" {
		return now
	}
	return s.tr("empty", s.title(key))
}

func (s *Speaker) title(key string) string {
	i := slices.IndexFunc(s.Settings, func(x Setting) bool { return x.Key == key })
	if i < 0 {
		return key
	}
	return s.Settings[i].Title.In(s.Lang)
}

func (s *Speaker) shown(v any) string {
	if b, ok := v.(bool); ok {
		return s.tr(map[bool]string{true: "yes", false: "no"}[b])
	}
	return Display(v)
}

func (s *Speaker) values(list []string, name func(string) string) string {
	var out []string
	for _, v := range list {
		if v = s.value(v); name != nil {
			v = name(v)
		}
		out = append(out, v)
	}
	return s.list(out)
}

func (s *Speaker) named(prefix string) func(string) string {
	return func(v string) string {
		if _, ok := i18n.Catalogs[s.Lang][prefix+v]; ok {
			return i18n.RawTr(s.Lang, prefix+v)
		}
		return v
	}
}

func (s *Speaker) statuses(list []StatusIs) string {
	var out []string
	for _, x := range list {
		if x.Category != "" {
			out = append(out, s.tr("category", s.named("cat.")(x.Category)))
			continue
		}
		key := s.value(x.Key)
		if s.Workflow != nil {
			if st := s.Workflow.Status(key); st != nil {
				key = st.Label
			}
		}
		out = append(out, s.tr("quote", key))
	}
	return s.list(out)
}

// Say puts the table in words; nothing of the package runs.
func (s *Speaker) Say(c Check) Said {
	when := []string{s.values(c.Event, func(v string) string { return s.tr("event." + v) })}
	add := func(key string, has bool, text func() string) {
		if has {
			when = append(when, s.tr(key, text()))
		}
	}
	add("from", len(c.From) > 0, func() string { return s.statuses(c.From) })
	add("to", len(c.To) > 0, func() string { return s.statuses(c.To) })
	add("why", len(c.Why) > 0, func() string { return s.values(c.Why, func(v string) string { return s.tr("why." + v) }) })
	add("type", len(c.Type) > 0, func() string { return s.values(c.Type, s.named("type.")) })
	add("priority", len(c.Priority) > 0, func() string { return s.values(c.Priority, nil) })
	add("label", len(c.Label) > 0, func() string { return s.values(c.Label, nil) })
	add("assignee", len(c.Assignee) > 0, func() string { return s.values(c.Assignee, nil) })
	for _, k := range slices.Sorted(maps.Keys(c.Settings)) {
		var values []string
		for _, v := range c.Settings[k] {
			values = append(values, s.shown(v))
		}
		when = append(when, s.tr("setting", s.title(k), s.list(values)))
	}
	return Said{Name: c.Name, When: strings.Join(when, ", "), Then: s.then(c)}
}

// Script is what can be said of doska.rule.status.
func (s *Speaker) Script() Said {
	return Said{When: s.tr("event." + luaapi.EventStatus), Then: s.tr("script")}
}

func (s *Speaker) then(c Check) string {
	if c.Run {
		return s.tr("script")
	}
	answer := c.Answer
	if strings.HasPrefix(answer, "@") {
		answer = Display(s.Values[strings.TrimPrefix(answer, luaapi.RefSetting)])
		if answer == "" {
			return s.value(c.Answer)
		}
	}
	if answer == luaapi.AnswerPass {
		return s.tr("pass")
	}
	// braces of the text are left: they are filled in when the check is asked
	say := s.tr("say."+answer, c.Say)
	if c.Need == nil {
		return say
	}
	return fmt.Sprintf("%s; %s", s.tr("need", s.needs(c.Need)), s.tr("else", say))
}

func (s *Speaker) needs(n *Need) string {
	var out []string
	add := func(has bool, text string) {
		if has {
			out = append(out, text)
		}
	}
	of := func(prefix string) func(string) string {
		return func(v string) string {
			if v == "" {
				v = "none"
			}
			return s.tr(prefix + v)
		}
	}
	add(len(n.Estimate) > 0, s.tr("need.estimate", s.values(n.Estimate, of("estimate."))))
	add(n.Anybody, s.tr("need.anybody"))
	add(len(n.Assignee) > 0, s.tr("assignee", s.values(n.Assignee, nil)))
	add(len(n.Label) > 0, s.tr("label", s.values(n.Label, nil)))
	add(len(n.Checklist) > 0, s.tr("need.checklist", s.values(n.Checklist, strings.ToUpper)))
	if len(n.PullRequest) == len(luaapi.ValueSets[luaapi.ValuesPull]) {
		add(true, s.tr("need.pull_any"))
	} else {
		add(len(n.PullRequest) > 0, s.tr("need.pull", s.values(n.PullRequest, of("pull."))))
	}
	add(len(n.Tests) > 0, s.tr("need.tests", s.values(n.Tests, of("tests."))))
	add(n.Subtasks, s.tr("need.subtasks"))
	add(n.Comment, s.tr("need.comment"))
	return strings.Join(out, ", ")
}

// Rule is how REST and MCP name the check.
func (c Check) Rule(id string) string { return id + "/" + c.Name }
