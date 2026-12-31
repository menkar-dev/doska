package web

import (
	"context"
	"encoding/json"
	"html/template"
	"log"
	"maps"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func init() {
	maps.Copy(funcs, typeFuncs(i18n.DefaultLng, issue.StandardTypes))
}

// typeFuncs draw a type by its key with the dictionary of the page.
func typeFuncs(lang string, types issue.Types) template.FuncMap {
	label := func(key string) string { return types.Name(lang, key) }
	// a key nobody has is drawn as a task
	find := func(key string) issue.TaskType {
		t, ok := types.Find(key)
		if !ok {
			return issue.StandardTypes[0]
		}
		return t
	}
	return template.FuncMap{
		"typeLabel": label,
		"typeIcon":  func(key string) template.HTML { return store.TypeIcon(find(key)) },
		"typeColor": func(key string) string { return store.TypeColor(find(key)) },
		"isTop":     func(key string) bool { return types.Level(key) == issue.LevelTop },
		"isSub":     func(key string) bool { return types.Level(key) == issue.LevelSub },
		// whether the project has a type for subtasks
		"hasSub": func(sets map[string]issue.ProjectTypes, project string) bool {
			return len(sets[project].Filter(types).At(issue.LevelSub)) > 0
		},
		// the types of the project, every one without a project
		"typesOf": func(sets map[string]issue.ProjectTypes, project string) issue.Types {
			return sets[project].Filter(types)
		},
		"firstStandard": func() string {
			if keys := (issue.ProjectTypes{}).Filter(types).OfLevel(issue.LevelStandard); len(keys) > 0 {
				return keys[0]
			}
			return ""
		},
		// the first top type the project has; empty when it has none
		"topType": func(sets map[string]issue.ProjectTypes, project string) string {
			own := sets[project].Filter(types).OfLevel(issue.LevelTop)
			if len(own) == 0 {
				return ""
			}
			return own[0]
		},
	}
}

func setsJSON(sets map[string]issue.ProjectTypes) string {
	if len(sets) == 0 {
		return ""
	}
	b, _ := json.Marshal(sets)
	return string(b)
}

// typesOfPage reads the dictionary once for a page, with the sets of the projects the page lists and of no others.
func (a *app) typesOfPage(ctx context.Context, projects []*service.ProjectDTO) (issue.Types, map[string]issue.ProjectTypes) {
	types, err := a.store.Types(ctx)
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("issue types: %v", err)
		}
		return issue.StandardTypes, nil
	}
	all, err := a.store.ProjectTypeSets(ctx)
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("issue types of projects: %v", err)
		}
		return types, nil
	}
	var out map[string]issue.ProjectTypes
	for _, p := range projects {
		if set, ok := all[p.Key]; ok {
			if out == nil {
				out = map[string]issue.ProjectTypes{}
			}
			out[p.Key] = set
		}
	}
	return types, out
}

// typeLine is a row of the list of types; IconKey is empty for an icon that is no ready pictogram.
type typeLine struct {
	service.IssueTypeDTO
	IconKey string
	Names   []string // of the first projects that have the type
	More    int
	All     bool
	Data    string // the keys of the projects, for the window
}

type pictogramView struct {
	Key  string
	Icon template.HTML
}

type typeSection struct {
	Lines []typeLine
	// the projects the window of a type chooses from
	Projects   []*service.ProjectDTO
	Pictograms []pictogramView
}

func (a *app) typeSection(ctx context.Context, projects []*service.ProjectDTO) (*typeSection, error) {
	types, err := a.svc.Types().List(ctx)
	if err != nil {
		return nil, err
	}
	out := &typeSection{}
	// a simple project shows nothing of types, an archived one takes no change
	for _, p := range projects {
		if p.Mode != "simple" && !p.Archived {
			out.Projects = append(out.Projects, p)
		}
	}
	for _, p := range issue.Pictograms {
		out.Pictograms = append(out.Pictograms, pictogramView{p.Key, store.TypeIcon(issue.TaskType{Icon: p.Body})})
	}
	// the archived ones stay last: the arrows move a row among the others
	slices.SortStableFunc(types, func(a, b service.IssueTypeDTO) int {
		if a.Archived == b.Archived {
			return 0
		}
		if a.Archived {
			return 1
		}
		return -1
	})
	for _, t := range types {
		l := typeLine{IssueTypeDTO: t}
		if i := slices.IndexFunc(issue.Pictograms, func(p issue.Pictogram) bool { return p.Body == t.Icon }); i >= 0 {
			l.IconKey = issue.Pictograms[i].Key
		}
		keys := []string{}
		for _, p := range out.Projects {
			if slices.Contains(t.Projects, p.Key) {
				keys, l.Names = append(keys, p.Key), append(l.Names, p.Name)
			}
		}
		l.All = len(keys) > 0 && len(keys) == len(out.Projects)
		if len(l.Names) > fieldNames {
			l.Names, l.More = l.Names[:fieldNames], len(l.Names)-fieldNames
		}
		data, err := json.Marshal(keys)
		if err != nil {
			return nil, err
		}
		l.Data = string(data)
		out.Lines = append(out.Lines, l)
	}
	return out, nil
}

type projectTypeRow struct {
	Key               string
	Checked, Archived bool
	Default           bool
}

// projectTypeRows are the types on offer and the archived ones the project still names.
func (a *app) projectTypeRows(ctx context.Context, project string) ([]projectTypeRow, error) {
	set, err := a.svc.Types().Project(ctx, project)
	if err != nil {
		return nil, err
	}
	types, err := a.svc.Types().List(ctx)
	if err != nil {
		return nil, err
	}
	var out []projectTypeRow
	for _, t := range types {
		in := slices.Contains(set.Types, t.Key)
		if t.Archived && !in {
			continue
		}
		out = append(out, projectTypeRow{t.Key, in, t.Archived, t.Key == set.Default})
	}
	return out, nil
}
