package extension

import (
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/luarule"
	"github.com/menkar-dev/doska/internal/workflow"
)

// text puts in what a value refers to; "" when the setting has no value.
func text(v string, e *issue.RuleEvent, settings map[string]any) string {
	if v == luaapi.RefWho {
		return e.Who
	}
	if key, ok := strings.CutPrefix(v, luaapi.RefSetting); ok {
		return Display(settings[key])
	}
	return v
}

// anyOf: an empty list asks for nothing. A reference to a setting without a value fits nothing.
func anyOf(list []string, has string, e *issue.RuleEvent, settings map[string]any) bool {
	return len(list) == 0 || has != "" && slices.ContainsFunc(list, func(v string) bool { return strings.EqualFold(text(v, e, settings), has) })
}

func anyLabel(list, has []string, e *issue.RuleEvent, settings map[string]any) bool {
	return slices.ContainsFunc(has, func(tag string) bool { return anyOf(list, tag, e, settings) })
}

func anyStatus(list []StatusIs, st *workflow.WStatus, e *issue.RuleEvent, settings map[string]any) bool {
	// an issue that is new here comes from the backlog
	key, category := "", "backlog"
	if st != nil {
		key, category = st.Key, st.Category
	}
	return len(list) == 0 || slices.ContainsFunc(list, func(s StatusIs) bool {
		if s.Category != "" {
			return s.Category == category
		}
		return key != "" && text(s.Key, e, settings) == key
	})
}

// sameValue compares numbers by value: they come back from the store as floats.
func sameValue(a, b any) bool {
	number := func(v any) (float64, bool) {
		switch x := v.(type) {
		case int64:
			return float64(x), true
		case float64:
			return x, true
		}
		return 0, false
	}
	x, ok := number(a)
	y, ok2 := number(b)
	if ok || ok2 {
		return ok && ok2 && x == y
	}
	return a == b
}

// matches: the check is about this change. What has to be read goes last.
func (c *Check) matches(e *issue.RuleEvent, settings map[string]any) (bool, error) {
	if !slices.Contains(c.Event, e.Name) || !anyStatus(c.From, e.From, e, settings) || !anyStatus(c.To, e.To, e, settings) ||
		len(c.Why) > 0 && !slices.Contains(c.Why, e.Why) ||
		!anyOf(c.Type, e.State.Type, e, settings) || !anyOf(c.Priority, issue.PriorityLabel(e.State.Priority), e, settings) ||
		!anyOf(c.Assignee, e.State.Assignee, e, settings) {
		return false, nil
	}
	for key, list := range c.Settings {
		if !slices.ContainsFunc(list, func(v any) bool { return sameValue(v, settings[key]) }) {
			return false, nil
		}
	}
	if len(c.Label) == 0 {
		return true, nil
	}
	tags, err := e.Labels()
	return err == nil && anyLabel(c.Label, tags, e, settings), err
}

// answer of a table: "" when all that is needed is there, issue.RuleBroken with the reason when it cannot tell.
func (c *Check) answer(e *issue.RuleEvent, settings map[string]any) (kind, say string, reason i18n.M, err error) {
	places := map[string]string{}
	if c.Need != nil {
		ok, missing, err := c.Need.met(e, settings, places)
		switch {
		case err != nil:
			return "", "", reason, err
		case missing != "":
			return issue.RuleBroken, "", issue.Ev("ev.ext.setting", missing), nil
		case ok:
			return "", "", reason, nil
		}
	}
	kind = c.Answer
	if key, ok := strings.CutPrefix(kind, luaapi.RefSetting); ok {
		if kind = Display(settings[key]); kind == "" {
			return issue.RuleBroken, "", issue.Ev("ev.ext.setting", key), nil
		}
	}
	if kind == luaapi.AnswerPass {
		return "", "", reason, nil
	}
	if strings.Contains(c.Say, "{subtasks}") && places["subtasks"] == "" {
		f, err := e.Family()
		if err != nil {
			return "", "", reason, err
		}
		places["subtasks"] = strconv.Itoa(f.SubtasksOpen)
	}
	return kind, c.fill(e, settings, places), reason, nil
}

// met asks for everything, so that the text can name all that is missing. missing is a setting without a value.
func (n *Need) met(e *issue.RuleEvent, settings map[string]any, places map[string]string) (ok bool, missing string, err error) {
	for _, list := range [][]string{n.Assignee, n.Label} {
		for _, v := range list {
			if key, ref := strings.CutPrefix(v, luaapi.RefSetting); ref && settings[key] == nil {
				return false, key, nil
			}
		}
	}
	ok = true
	s := e.State
	if len(n.Estimate) > 0 && !(slices.Contains(n.Estimate, "points") && s.Points != nil || slices.Contains(n.Estimate, "hours") && s.Hours != nil) {
		ok = false
	}
	if n.Anybody && s.Assignee == "" || !anyOf(n.Assignee, s.Assignee, e, settings) || n.Comment && e.Comment == "" {
		ok = false
	}
	if len(n.Label) > 0 {
		tags, err := e.Labels()
		if err != nil {
			return false, "", err
		}
		ok = ok && anyLabel(n.Label, tags, e, settings)
	}
	if len(n.Checklist) > 0 {
		var unmet []string
		done := false
		for _, name := range n.Checklist {
			items, err := e.Checklist(map[string]string{"dor": issue.FieldDoR, "dod": issue.FieldDoD}[name])
			if err != nil {
				return false, "", err
			}
			left := 0
			for _, it := range items {
				if it.Required && !it.Done {
					unmet = append(unmet, it.Text)
					left++
				}
			}
			done = done || left == 0
		}
		if ok = ok && done; !done {
			places["items"] = strings.Join(unmet, "; ")
		}
	}
	if len(n.PullRequest) > 0 || len(n.Tests) > 0 {
		git, err := e.Git()
		if err != nil {
			return false, "", err
		}
		if len(n.PullRequest) > 0 && !slices.ContainsFunc(git.Pulls, func(p *issue.GitPullRow) bool { return slices.Contains(n.PullRequest, p.State) }) {
			ok = false
		}
		if len(n.Tests) > 0 {
			var bad []string
			for _, p := range git.Pulls {
				if p.State == "open" && !slices.Contains(n.Tests, p.Tests) {
					bad = append(bad, "#"+strconv.Itoa(p.Number))
				}
			}
			if len(bad) > 0 {
				ok, places["pull"] = false, strings.Join(bad, ", ")
			}
		}
	}
	if n.Subtasks {
		f, err := e.Family()
		if err != nil {
			return false, "", err
		}
		if f.SubtasksOpen > 0 {
			ok, places["subtasks"] = false, strconv.Itoa(f.SubtasksOpen)
		}
	}
	return ok, "", nil
}

func (c *Check) fill(e *issue.RuleEvent, settings map[string]any, places map[string]string) string {
	label := func(s *workflow.WStatus) string {
		if s == nil {
			return ""
		}
		return s.Label
	}
	out := placeRe.ReplaceAllStringFunc(c.Say, func(at string) string {
		name := at[1 : len(at)-1]
		var v string
		if key, ok := strings.CutPrefix(name, luaapi.PlaceSetting); ok {
			v = Display(settings[key])
		} else {
			switch name {
			case "issue":
				v = e.Handle()
			case "title":
				v = e.State.Title
			case "from":
				v = label(e.From)
			case "to":
				v = label(e.To)
			case "who":
				v = e.Who
			case "assignee":
				v = e.State.Assignee
			case "sprint":
				if v = e.Sprint; v == "" {
					v = e.State.SprintName
				}
			default:
				v = places[name]
			}
		}
		if v == "" {
			return "—"
		}
		return v
	})
	return luarule.Clean(out)
}
