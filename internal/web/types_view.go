package web

import (
	"context"
	"encoding/json"
	"html/template"
	"log"
	"maps"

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
