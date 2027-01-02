package view

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

func TestVelocitySVGEscapesSprintName(t *testing.T) {
	v := &service.VelocityDTO{Sprints: []service.VelocitySprintDTO{{ID: 1, Name: "<b>A</b>", Committed: 8, Done: 3, Scope: 8}}, Average: 3}
	svg := string(VelocitySVGLang(i18n.DefaultLng, v))
	if !strings.Contains(svg, "&lt;b&gt;A&lt;/b&gt;") || strings.Contains(svg, "<b>") {
		t.Fatalf("velocity SVG не экранирует имя: %s", svg)
	}
}

func TestFlowSVGDrawsCategories(t *testing.T) {
	f := &service.FlowDTO{Unit: "tasks", Days: []service.FlowDayDTO{{Day: "2026-11-02", Values: map[string]int{"done": 1, "backlog": 2}}}}
	if !strings.Contains(string(FlowSVGLang(i18n.DefaultLng, f, i18n.FallbackNames(i18n.DefaultLng))), `class="c-done"`) {
		t.Fatal("CFD SVG")
	}
}
