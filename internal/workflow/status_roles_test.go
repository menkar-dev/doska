package workflow

import (
	"reflect"
	"testing"
)

// роли статусов из категории и флагов — на трёх процессах, без базы.
func TestWorkflowRoles(t *testing.T) {
	std := RoleWF(
		WStatus{Key: "todo", Category: "backlog"},
		WStatus{Key: "in_progress", Category: "active"},
		WStatus{Key: "waiting_owner", Category: "waiting", WaitsOwner: true},
		WStatus{Key: "waiting_device", Category: "waiting"},
		WStatus{Key: "done", Category: "done"})
	strict := RoleWF(
		WStatus{Key: "todo", Category: "backlog"},
		WStatus{Key: "ready", Category: "active", Queue: true},
		WStatus{Key: "doing", Category: "active"},
		WStatus{Key: "review", Label: "Code Review", Category: "active"},
		WStatus{Key: "qa", Category: "active"},
		WStatus{Key: "wait_me", Category: "waiting", WaitsOwner: true},
		WStatus{Key: "wait_hw", Category: "waiting"},
		WStatus{Key: "wait_vendor", Category: "waiting"},
		WStatus{Key: "done", Category: "done"}, WStatus{Key: "cancelled", Category: "cancelled"})
	minimal := RoleWF(
		WStatus{Key: "open", Category: "backlog"},
		WStatus{Key: "wip", Category: "active"},
		WStatus{Key: "closed", Category: "done"})
	cases := []struct {
		name string
		wf   *Workflow
		want StatusRoles
	}{
		{"standard", std, StatusRoles{RoleProgress: {"in_progress"}, RoleWaitsOwner: {"waiting_owner"}, RoleWaitsDevice: {"waiting_device"}}},
		{"strict", strict, StatusRoles{roleQueue: {"ready"}, RoleProgress: {"doing", "qa"}, RoleReview: {"review"},
			RoleWaitsOwner: {"wait_me"}, RoleWaitsDevice: {"wait_hw", "wait_vendor"}}},
		{"minimal", minimal, StatusRoles{RoleProgress: {"wip"}}},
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
		if got := c.wf.Roles()[RoleWaitsDevice]; !reflect.DeepEqual(got, waiting) {
			t.Errorf("%s: waits_device %v, waiting без waits_owner %v", c.name, got, waiting)
		}
	}
	if k := minimal.Roles().First(RoleReview); k != "" {
		t.Errorf("в минимальном процессе нет ревью, а First = %q", k)
	}
	// Ревью сильнее очереди: так «на ревью» считалось и раньше.
	if r := StatusRole("review", "active", true, false); r != RoleReview {
		t.Errorf("review с флагом очереди: %q", r)
	}
	if r := StatusRole("review", "waiting", false, false); r != RoleWaitsDevice {
		t.Errorf("review вне категории active — не ревью: %q", r)
	}
}
