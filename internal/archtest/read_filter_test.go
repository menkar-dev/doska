package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// reading these tables must go through the visibility condition
var taskTables = regexp.MustCompile(`(?is)\b(FROM|JOIN)\s+(tasks|task_state|task_keys|task_tags|task_links|entries|entry_revisions|attachments|worklogs|notifications|watchers|versions|sprint_tasks|sprint_members|sprint_burndown|flow_daily)\b`)

// declared in store/access.go
var visHelpers = set("VisSQL", "VisLit", "AndVis", "AndTaskVis", "visPart", "canSee", "CanSee", "CanSeeTask", "RedactLog", "TaskVisible", "newHiddenView", "scanSprints")

// "package/file:function" -> why it does not leak
var unfiltered = reasons(map[string][]string{
	"счётчик открытых задач агента: только администратору, для чистки справочника": {"store/agent_repo.go:agentRepo.Facts"},
	"запуск агента: решение и ключ карточки для программы запуска и журнала, читающему не отдаётся": {
		"store/run_repo.go:runRepo.RunIssueOf",
		"store/run_repo.go:runRepo.StaleRuns",
	},
	"входящие демо owner сразу после установки, по ключу демо-проекта": {"store/notifications_repo.go:notifyOwnerComments"},
	"custom field definitions, administrator only: counting option use and rebuilding search text, nothing about a task goes out": {
		"store/field_repo.go:fieldTx.FieldValues",
		"store/field_repo.go:fieldTx.ReindexField",
		"store/entry_repo.go:fieldTx.rewriteFieldKeys",
	},
	"how many issues hold a type, administrator only, for refusing to remove it or change its level": {"store/type_repo.go:typeTx.TypeUse"},
	"how many issues hold each type, for the administrator's list of types":                          {"store/type_repo.go:Store.TypeCounts"},
	"обрывок запроса: условие добавляет вызывающий": {
		"store/entry_repo.go:entryCols",
		"store/label_repo.go:labelSelect",
		"store/project_repo.go:projectSelect",
		"store/sprint_repo.go:sprintPartial",
		"store/task_repo.go:taskFrom",
		"store/task_repo.go:taskCols",
		"store/version_repo.go:versionCols",
		"store/worklog_repo.go:worklogCols",
		"store/store.go:OpenBlockerSQL",
		"store/reports.go:flowSnapSelect",
	},
	"по номеру задачи, видимость которой уже проверил сценарий": {
		"store/attachment_repo.go:scanAttachments",
		"store/entry_repo.go:entryRepo.RevisionCount",
		"store/entry_repo.go:entryRepo.Revisions",
		"store/entry_repo.go:entryRepo.TaskEntries",
		"store/notifications_repo.go:notificationRepo.Watchers",
		"store/report_repo.go:reportRepo.StatusChangedAt",
		"store/sprint_repo.go:sprintRepo.PastSprints",
	},
	"по проекту или версии, видимость которых уже проверил сценарий": {
		"store/report_repo.go:reportRepo.VersionCategories",
		"store/version_repo.go:versionsFrom",
		"store/version_repo.go:versionRepo.VersionByName",
		"store/version_repo.go:versionRepo.OpenVersionNames",
		"store/version_repo.go:versionRepo.VersionHead",
		"store/version_repo.go:versionRepo.versionName",
	},
	"отдаёт проект задачи или версии: по нему видимость и решают": {
		"store/task_repo.go:taskRepo.ProjectOf",
		"store/task_repo.go:taskRepo.Assignee",
		"store/task_repo.go:taskRepo.AuthorID",
		"store/task_repo.go:Store.projectOfTask",
		"store/version_repo.go:versionRepo.VersionByNumber",
	},
	"ссылка → номер: видимость проверяют ResolveRef и TaskVisible": {
		"store/task_repo.go:taskRepo.TaskBySeq",
		"store/task_repo.go:taskRepo.TaskByOldKey",
	},
	"журнал ошибок расширений: только администратору доски": {
		"store/extension_repo.go:extensionRepo.ExtensionErrors",
		"store/extension_repo.go:extensionTx.AddExtensionError",
	},
	"правило расширения видит свой проект, о чужой задаче — только закрыта ли она": {
		"store/extension_repo.go:ruleFamily",
		"store/rule_read_repo.go:ruleIssueCols",
		"store/rule_read_repo.go:ruleReadRepo.RuleRelated",
	},
	"невидимые концы связей скрывает decorateIn и сценарий": {
		"store/task_repo.go:taskRepo.Links",
	},
	"подпись задачи: перед показом проверяет TaskVisible, события скрывает RedactLog": {
		"store/task_repo.go:TaskInfo",
	},
	"правила и записи: по всей доске, читающему не отдаётся": {
		"store/attachment_repo.go:attachmentRepo.HasContent",
		"store/attachment_repo.go:attachmentRepo.UsedBytes",
		"store/attachment_repo.go:attachmentRepo.CountAttachments",
		"store/attachment_repo.go:attachmentTx.DeleteAttachment",
		"store/attachment_repo.go:usedHashes",
		"store/attachment_repo.go:contentRefs",
		"store/effects_repo.go:effectPorts.WatchTarget",
		"store/effects_repo.go:effectPorts.Seen",
		"store/effects_repo.go:effectPorts.Dependents",
		"store/effects_repo.go:blockerFacts.State",
		"store/label_repo.go:labelRepo.LabelTasks",
		"store/link_repo.go:linkRepo.LinkExists",
		"store/link_repo.go:linkRepo.LinkedFrom",
		"store/link_repo.go:linkTx.DeleteLink",
		"store/link_repo.go:linkRepo.TypeFacts",
		"store/link_repo.go:openBlockersTx",
		"store/notifications_repo.go:notificationTx.TaskExists",
		"store/notifications_repo.go:notificationTx.RemoveWatcher",
		"store/notifications_repo.go:notificationTx.RemoveImportWatchers",
		"store/import_repo.go:importReads.Imported",
		"store/import_repo.go:importReads.TakenNumbers",
		"store/import_repo.go:importReads.ImportVersions",
		"store/import_repo.go:importReads.BlockEdges",
		"store/notifications_repo.go:notificationTx.Prune",
		"store/notifications_repo.go:notificationTx.DropEntry",
		"store/notifications_repo.go:notificationTx.DropEntries",
		"store/project_repo.go:projectRepo.UsedPrefixes",
		"store/project_repo.go:projectRepo.OtherLinked",
		"store/project_repo.go:projectRepo.ProjectTaskCount",
		"store/project_repo.go:projectTx.RemoveFlowDaily",
		"store/sprint_repo.go:sprintRepo.SprintProjects",
		"store/sprint_repo.go:sprintTx.Freeze",
		"store/sprint_repo.go:sprintTx.SnapBurndown",
		"store/report_repo.go:Store.snapFlow",
		"store/task_repo.go:refsTx",
		"store/user_repo.go:userRepo.AuthorTaken",
		"store/version_repo.go:versionRepo.VersionNameTaken",
		"store/version_repo.go:versionTx.RemoveVersion",
		"store/workflow_repo.go:movableQuery",
		"store/worklog_repo.go:worklogTx.DeleteWorklog",
	},
	"проверка перед стартом: есть ли на доске хоть что-то": {"store/pgstore.go:HoldsBoard"},
	"только администратору": {
		"store/user_repo.go:userRepo.LastSeen",
		"store/workflow_repo.go:workflowRepo.StatusCounts",
		"store/workflow_repo.go:workflowRepo.ProjectStatusCounts",
	},
	"one project, after its administer right was checked (mode switch)": {
		"store/mode_repo.go:projectRepo.ModeCounts",
		"store/mode_repo.go:projectRepo.ParkedCards",
		"store/mode_repo.go:projectTx.DropParked",
	},
	"a write that answers nothing: parked cards follow a renamed status key": {
		"store/workflow_repo.go:workflowTx.RenameStatuses",
	},
	"только дни среза, без чисел": {
		"store/report_repo.go:reportRepo.FlowSeedDay",
		"store/report_repo.go:reportRepo.FlowDays",
	},
	"флаг «ждёт owner»: по нему отбирают из уже видимых": {
		"store/report_repo.go:reportRepo.WaitsOwnerTasks",
	},
	"точки всей доски: отдаёт их SprintBurndown только видящему всё": {
		"store/sprint_repo.go:sprintRepo.BurndownPoints",
	},
	"условие о видимой задаче внутри запроса List": {"jql/jql.go:jqlLabel", "jql/jql.go:jqlSprint", "jql/jql.go:jqlSprintCount"},
})

// they read the whole board because of what the file is for
var unfilteredFiles = map[string]string{
	"store/journal_status_ids.go":     "миграции",
	"store/sprint_tails_migration.go": "миграции",
	"store/directory_migration.go":    "миграции",
	"store/assignee_migration.go":     "migration: the whole board is read",
	"store/demo_repo.go":              "заливка и удаление демо-проекта по его же ключу, только администратор",
	"store/task_tx.go":                "единица работы: правила и записи задачи, право на которую уже проверено",
}

func reasons(byReason map[string][]string) map[string]string {
	out := map[string]string{}
	for why, keys := range byReason {
		for _, k := range keys {
			out[k] = why
		}
	}
	return out
}

func taskReads(t *testing.T, name string, src any) map[string]bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	scan := func(who string, n ast.Node) {
		reads, helped := false, false
		ast.Inspect(n, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				reads = reads || x.Kind == token.STRING && taskTables.MatchString(x.Value)
			case *ast.Ident:
				helped = helped || visHelpers[x.Name]
			}
			return true
		})
		if reads {
			out[who] = helped
		}
	}
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *ast.FuncDecl:
			scan(funcName(x), x)
		case *ast.GenDecl:
			for _, s := range x.Specs {
				if v, ok := s.(*ast.ValueSpec); ok {
					scan(v.Names[0].Name, v)
				}
			}
		}
	}
	return out
}

func TestTaskReadsGoThroughVisibility(t *testing.T) {
	seen := map[string]bool{}
	filtered := 0
	for _, dir := range []string{"store", "jql", "issue", "service", "web", "mcp"} {
		files, err := filepath.Glob(filepath.Join("..", dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("нет исходников %s: %v", dir, err)
		}
		for _, file := range files {
			base := filepath.Base(file)
			if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, "_kit.go") {
				continue
			}
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for fn, helped := range taskReads(t, base, src) {
				key := dir + "/" + base + ":" + fn
				whole := dir + "/" + base
				if helped {
					filtered++
				}
				if unfilteredFiles[whole] != "" {
					seen[whole] = true
					continue
				}
				seen[key] = true
				switch {
				case helped && unfiltered[key] != "":
					t.Errorf("%s фильтруется — уберите из unfiltered", key)
				case !helped && unfiltered[key] == "":
					t.Errorf("%s читает задачи без условия видимости (VisSQL и родня из store/access.go)", key)
				}
			}
		}
	}
	if filtered < 20 {
		t.Errorf("чтений с условием видимости подозрительно мало: %d", filtered)
	}
	var stale []string
	for k := range unfiltered {
		if !seen[k] {
			stale = append(stale, k)
		}
	}
	for k := range unfilteredFiles {
		if !seen[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	for _, k := range stale {
		t.Errorf("%s в исключениях, но задач не читает", k)
	}
}

func TestTaskReadsScannerCatchesRawQuery(t *testing.T) {
	got := taskReads(t, "x.go", "package x\nfunc raw() { q(`SELECT id FROM tasks`) }\nfunc ok() { VisSQL(); q(`SELECT 1 FROM entries e JOIN\n tasks t`) }\nfunc other() { q(`SELECT 1 FROM projects`) }\n")
	if len(got) != 2 || got["raw"] || !got["ok"] {
		t.Errorf("сканер: %v", got)
	}
}
