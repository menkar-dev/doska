package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func roleWF(sts ...WStatus) *Workflow { return &Workflow{Statuses: sts} }

// DOSKA-138: роли статусов из категории и флагов — на трёх процессах, без базы.
func TestWorkflowRoles(t *testing.T) {
	std := roleWF(
		WStatus{Key: "todo", Category: "backlog"},
		WStatus{Key: "in_progress", Category: "active"},
		WStatus{Key: "waiting_owner", Category: "waiting", WaitsOwner: true},
		WStatus{Key: "waiting_device", Category: "waiting"},
		WStatus{Key: "done", Category: "done"})
	strict := roleWF(
		WStatus{Key: "todo", Category: "backlog"},
		WStatus{Key: "ready", Category: "active", Queue: true},
		WStatus{Key: "doing", Category: "active"},
		WStatus{Key: "review", Label: "Code Review", Category: "active"},
		WStatus{Key: "qa", Category: "active"},
		WStatus{Key: "wait_me", Category: "waiting", WaitsOwner: true},
		WStatus{Key: "wait_hw", Category: "waiting"},
		WStatus{Key: "wait_vendor", Category: "waiting"},
		WStatus{Key: "done", Category: "done"}, WStatus{Key: "cancelled", Category: "cancelled"})
	minimal := roleWF(
		WStatus{Key: "open", Category: "backlog"},
		WStatus{Key: "wip", Category: "active"},
		WStatus{Key: "closed", Category: "done"})
	cases := []struct {
		name string
		wf   *Workflow
		want StatusRoles
	}{
		{"standard", std, StatusRoles{roleProgress: {"in_progress"}, roleWaitsOwner: {"waiting_owner"}, roleWaitsDevice: {"waiting_device"}}},
		{"strict", strict, StatusRoles{roleQueue: {"ready"}, roleProgress: {"doing", "qa"}, roleReview: {"review"},
			roleWaitsOwner: {"wait_me"}, roleWaitsDevice: {"wait_hw", "wait_vendor"}}},
		{"minimal", minimal, StatusRoles{roleProgress: {"wip"}}},
	}
	for _, c := range cases {
		if got := c.wf.Roles(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: роли %v, ждали %v", c.name, got, c.want)
		}
		// waits_device — ровно waiting минус waits_owner.
		var waiting []string
		for _, st := range c.wf.Statuses {
			if st.Category == "waiting" && !st.WaitsOwner {
				waiting = append(waiting, st.Key)
			}
		}
		if got := c.wf.Roles()[roleWaitsDevice]; !reflect.DeepEqual(got, waiting) {
			t.Errorf("%s: waits_device %v, waiting без waits_owner %v", c.name, got, waiting)
		}
	}
	if k := minimal.Roles().First(roleReview); k != "" {
		t.Errorf("в минимальном процессе нет ревью, а First = %q", k)
	}
	// Ревью сильнее очереди: так «на ревью» считалось и раньше.
	if r := statusRole("review", "active", true, false); r != roleReview {
		t.Errorf("review с флагом очереди: %q", r)
	}
	if r := statusRole("review", "waiting", false, false); r != roleWaitsDevice {
		t.Errorf("review вне категории active — не ревью: %q", r)
	}
}

// DOSKA-138: ключ «ревью» читает только помощник ролей — остальной код не сравнивает ключи статусов.
func TestReviewKeyOnlyInRoleHelper(t *testing.T) {
	cmp := regexp.MustCompile(`[!=]=\s*"review"|"review"\s*[!=]=|case\s+"review"|[!=]=\s*roleReview|roleReview\s*[!=]=`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := strings.ReplaceAll(string(b), "\r\n", "\n")
		if f == "workflow.go" { // исключено только тело statusRole
			i := strings.Index(src, "func statusRole(")
			j := strings.Index(src[i:], "\n}\n")
			if i < 0 || j < 0 {
				t.Fatal("в workflow.go нет statusRole")
			}
			src = src[:i] + src[i+j:]
		}
		if strings.Contains(src, "reviewStatusKey") && f != "workflow.go" {
			t.Errorf("%s: reviewStatusKey читает только statusRole", f)
		}
		if f == "workflow.go" && codeUses(src, "reviewStatusKey") != 2 {
			t.Errorf("workflow.go: reviewStatusKey вне statusRole — только объявление и StatusRoles.Keys")
		}
		if m := cmp.FindString(src); m != "" {
			t.Errorf("%s: сравнение со статусом ревью: %q", f, m)
		}
	}
}

// DOSKA-138 (ревью): ключ в двух процессах — active в первом, waiting + waits_owner во втором.
// Задача второго, как на master, в «device», и число совпадает с выдачей своей ссылки.
func TestStatusSharedKeyAcrossWorkflows(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for _, c := range []struct {
		proj string
		k    WStatus
	}{
		{"pa", WStatus{Key: "shared", Label: "Shared", Category: "active"}},
		{"pb", WStatus{Key: "shared", Label: "Shared", Category: "waiting", WaitsOwner: true}},
	} {
		wf, err := s.CreateWorkflow(ctx, WorkflowInput{Name: "WF " + c.proj, Author: "test", Statuses: []WStatus{
			{Key: "todo", Label: "Backlog", Category: "backlog"}, c.k,
			{Key: "done", Label: "Done", Category: "done"}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateProject(ctx, ProjectInput{Key: c.proj, WorkflowID: wf.ID, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	mk(t, s, "во втором", func(n *NewTask) { n.Project = "pb" }, withStatus("shared"))
	rep, err := s.Status(ctx, "", "")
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

// DOSKA-138: инструкция MCP берёт ключи из процесса по умолчанию.
func TestMCPInstructionsFromRoles(t *testing.T) {
	std := roleWF(
		WStatus{Key: "in_progress", Category: "active"},
		WStatus{Key: "waiting_owner", Category: "waiting", WaitsOwner: true},
		WStatus{Key: "waiting_device", Category: "waiting"}).Roles()
	got := mcpInstructions("Standard", std)
	for _, k := range []string{"in_progress", "waiting_owner", "waiting_device"} {
		if !strings.Contains(got, k) {
			t.Errorf("в инструкции нет %q", k)
		}
	}
	if strings.ContainsAny(got, "{}") {
		t.Errorf("остались заготовки: %q", got[strings.IndexAny(got, "{}"):])
	}
	renamed := roleWF(
		WStatus{Key: "doing", Category: "active"},
		WStatus{Key: "wait_me", Category: "waiting", WaitsOwner: true},
		WStatus{Key: "wait_hw", Category: "waiting"}).Roles()
	got = mcpInstructions("Flow", renamed)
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
	got = mcpInstructions("Min", roleWF(WStatus{Key: "wip", Category: "active"}).Roles())
	if strings.Contains(got, "waiting_") || strings.ContainsAny(got, "{}") || strings.Contains(got, "waiting (") {
		t.Errorf("процесс без ждущих статусов: %q", got)
	}
	if !strings.Contains(got, "category waiting with a comment") {
		t.Errorf("фраза про waiting сломана")
	}
}

// DOSKA-138: настоящий процесс по умолчанию отдаёт ключи «Стандартного».
func TestMCPInstructionsDefaultWorkflow(t *testing.T) {
	s := newTestStore(t)
	got := mcpInstructions(defaultRoles(s))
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

// DOSKA-138: подписи счётчиков — ключи каталога, не английские литералы.
func TestCounterLabelsAreCatalogKeys(t *testing.T) {
	var keys []string
	for _, k := range dashCountKeys {
		keys = append(keys, k.I18n)
	}
	for _, k := range statusCatLabels {
		keys = append(keys, k.I18n)
	}
	for _, sp := range statusSections {
		keys = append(keys, sp.titleKey)
	}
	for _, k := range keys {
		for _, l := range langs {
			if catalogs[l][k] == "" {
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
