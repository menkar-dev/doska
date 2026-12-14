package web

import (
	"context"
	"github.com/menkar-dev/doska/internal/service"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/mcp"
	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// ключ «ревью» читает только помощник ролей — остальной код не сравнивает ключи статусов.
func TestReviewKeyOnlyInRoleHelper(t *testing.T) {
	cmp := regexp.MustCompile(`[!=]=\s*"review"|"review"\s*[!=]=|case\s+"review"|[!=]=\s*(?:workflow\.)?RoleReview|(?:workflow\.)?RoleReview\s*[!=]=`)
	files := goSources()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := strings.ReplaceAll(string(b), "\r\n", "\n")
		if f == "../workflow/workflow.go" { // исключено только тело statusRole
			i := strings.Index(src, "func StatusRole(")
			j := strings.Index(src[i:], "\n}\n")
			if i < 0 || j < 0 {
				t.Fatal("в workflow.go нет statusRole")
			}
			src = src[:i] + src[i+j:]
		}
		if strings.Contains(src, "reviewStatusKey") && f != "../workflow/workflow.go" {
			t.Errorf("%s: reviewStatusKey читает только statusRole", f)
		}
		if f == "../workflow/workflow.go" && codeUses(src, "reviewStatusKey") != 2 {
			t.Errorf("workflow.go: reviewStatusKey вне statusRole — только объявление и StatusRoles.Keys")
		}
		if m := cmp.FindString(src); m != "" {
			t.Errorf("%s: сравнение со статусом ревью: %q", f, m)
		}
	}
}

// Ключ в двух процессах — active в первом, waiting + waits_owner во втором. Задача второго — в
// «device», и число совпадает с выдачей своей ссылки.
func TestStatusSharedKeyAcrossWorkflows(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	for _, c := range []struct {
		proj string
		k    workflow.WStatus
	}{
		{"pa", workflow.WStatus{Key: "shared", Label: "Shared", Category: "active"}},
		{"pb", workflow.WStatus{Key: "shared", Label: "Shared", Category: "waiting", WaitsOwner: true}},
	} {
		wf, err := s.CreateWorkflow(ctx, store.WorkflowInput{Name: "WF " + c.proj, Author: "test", Statuses: []workflow.WStatus{
			{Key: "todo", Label: "Backlog", Category: "backlog"}, c.k,
			{Key: "done", Label: "Done", Category: "done"}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateProject(ctx, store.ProjectInput{Key: c.proj, WorkflowID: wf.ID, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	store.Mk(t, s, "во втором", func(n *store.NewTask) { n.Project = "pb" }, store.WithStatus("shared"))
	rep, err := view.Status(ctx, s, "", "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, l := range rep.Lists {
		got[l.Key] = l.Total
		if l.Href != "" && l.Key != "review" && statusTotal(t, s, l.Href) != l.Total {
			t.Errorf("секция %s: число %d, выдача своей ссылки %d", l.Key, l.Total, statusTotal(t, s, l.Href))
		}
	}
	if got["device"] != 1 || got["owner"] != 0 {
		t.Errorf("как на master задача в device, а не owner: %v", got)
	}
}

// инструкция MCP берёт ключи из процесса по умолчанию.
func TestMCPInstructionsFromRoles(t *testing.T) {
	std := workflow.RoleWF(
		workflow.WStatus{Key: "in_progress", Category: "active"},
		workflow.WStatus{Key: "waiting_owner", Category: "waiting", WaitsOwner: true},
		workflow.WStatus{Key: "waiting_device", Category: "waiting"}).Roles()
	got := mcp.McpInstructions("Standard", std)
	for _, k := range []string{"in_progress", "waiting_owner", "waiting_device"} {
		if !strings.Contains(got, k) {
			t.Errorf("в инструкции нет %q", k)
		}
	}
	if strings.ContainsAny(got, "{}") {
		t.Errorf("остались заготовки: %q", got[strings.IndexAny(got, "{}"):])
	}
	renamed := workflow.RoleWF(
		workflow.WStatus{Key: "doing", Category: "active"},
		workflow.WStatus{Key: "wait_me", Category: "waiting", WaitsOwner: true},
		workflow.WStatus{Key: "wait_hw", Category: "waiting"}).Roles()
	got = mcp.McpInstructions("Flow", renamed)
	if !strings.Contains(got, `"Flow" workflow`) {
		t.Errorf("в инструкции нет имени процесса: %q", got)
	}
	for _, k := range []string{"doing", "wait_me", "wait_hw"} {
		if !strings.Contains(got, k) {
			t.Errorf("в инструкции нет переименованного %q", k)
		}
	}
	for _, k := range []string{"in_progress", "waiting_owner", "waiting_device"} {
		if strings.Contains(got, k) {
			t.Errorf("в инструкции остался литерал %q", k)
		}
	}
	// Нет ролей — оговорки опущены, а не оставлены литералом.
	got = mcp.McpInstructions("Min", workflow.RoleWF(workflow.WStatus{Key: "wip", Category: "active"}).Roles())
	if strings.Contains(got, "waiting_") || strings.ContainsAny(got, "{}") || strings.Contains(got, "waiting (") {
		t.Errorf("процесс без ждущих статусов: %q", got)
	}
	if !strings.Contains(got, "category waiting with a comment") {
		t.Errorf("фраза про waiting сломана")
	}
}

// настоящий процесс по умолчанию отдаёт ключи «Стандартного».
func TestMCPInstructionsDefaultWorkflow(t *testing.T) {
	s := store.NewTestStore(t)
	got := mcp.McpInstructions(mcp.DefaultRoles(service.New(s)))
	for _, k := range []string{"in_progress", "waiting_owner", "waiting_device"} {
		if !strings.Contains(got, k) {
			t.Errorf("в инструкции нет %q", k)
		}
	}
	if strings.ContainsAny(got, "{}") {
		t.Errorf("остались заготовки")
	}
	if !strings.Contains(got, `"Standard" workflow`) {
		t.Errorf("нет имени процесса по умолчанию")
	}
}

// подписи счётчиков — ключи каталога, не английские литералы.
func TestCounterLabelsAreCatalogKeys(t *testing.T) {
	var keys []string
	for _, k := range view.DashCountKeys {
		keys = append(keys, k.I18n)
	}
	for _, k := range view.StatusCatLabels {
		keys = append(keys, k.I18n)
	}
	for _, sp := range view.StatusSections {
		keys = append(keys, sp.TitleKey)
	}
	for _, k := range keys {
		for _, l := range i18n.Langs {
			if i18n.Catalogs[l][k] == "" {
				t.Errorf("ключа %q нет в каталоге %s", k, l)
			}
		}
	}
}

// codeUses — сколько строк кода (не комментариев) называют идентификатор.
func codeUses(src, id string) int {
	n := 0
	for _, l := range strings.Split(src, "\n") {
		if l = strings.TrimSpace(l); strings.Contains(l, id) && !strings.HasPrefix(l, "//") {
			n++
		}
	}
	return n
}
