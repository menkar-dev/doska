package view

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

func TestVelocitySVGEscapesSprintName(t *testing.T) {
	v := &service.VelocityDTO{Sprints: []service.VelocitySprintDTO{{ID: 1, Name: "<b>A</b>", Committed: 8, Done: 3, Scope: 8}}, Average: 3}
	svg := string(VelocitySVG(v))
	if !strings.Contains(svg, "&lt;b&gt;A&lt;/b&gt;") || strings.Contains(svg, "<b>") {
		t.Fatalf("velocity SVG не экранирует имя: %s", svg)
	}
}

func TestFlowSVGDrawsCategories(t *testing.T) {
	f := &service.FlowDTO{Unit: "tasks", Days: []service.FlowDayDTO{{Day: "2026-11-02", Values: map[string]int{"done": 1, "backlog": 2}}}}
	if !strings.Contains(string(FlowSVG(f)), `class="c-done"`) {
		t.Fatal("CFD SVG")
	}
}
