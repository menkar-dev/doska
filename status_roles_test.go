package main

import (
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
	cmp := regexp.MustCompile(`(?i)(status|key)\w*\s*[!=]=\s*"review"|"review"\s*[!=]=\s*\w*(status|key)`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "workflow.go" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		if strings.Contains(src, "reviewStatusKey") {
			t.Errorf("%s: reviewStatusKey читает только workflow.go (statusRole)", f)
		}
		if m := cmp.FindString(src); m != "" {
			t.Errorf("%s: сравнение ключа статуса с review: %q", f, m)
		}
	}
}

// DOSKA-138: инструкция MCP берёт ключи из процесса по умолчанию.
func TestMCPInstructionsFromRoles(t *testing.T) {
	std := roleWF(
		WStatus{Key: "in_progress", Category: "active"},
		WStatus{Key: "waiting_owner", Category: "waiting", WaitsOwner: true},
		WStatus{Key: "waiting_device", Category: "waiting"}).Roles()
	got := mcpInstructions(std)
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
	got = mcpInstructions(renamed)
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
	got = mcpInstructions(roleWF(WStatus{Key: "wip", Category: "active"}).Roles())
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
