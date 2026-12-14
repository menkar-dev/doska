package view

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

func TestBurndownSVGDrawsLines(t *testing.T) {
	s16, r13, r8 := 16, 13, 8
	days := []service.BurnDayDTO{
		{Day: "2026-12-01", Ideal: 8, Scope: &r8, Remaining: &r8},
		{Day: "2026-12-02", Ideal: 4, Scope: &s16, Remaining: &r13},
		{Day: "2026-12-03", Ideal: 0},
	}
	svg := string(BurndownSVGLang(i18n.DefaultLng, days))
	if !strings.Contains(svg, `class="remaining"`) || !strings.Contains(svg, `class="ideal"`) || !strings.Contains(svg, "Remaining 13 SP of 16") {
		t.Fatalf("SVG: %s", svg)
	}
}

func TestBurndownSVGSinglePointDrawsMarker(t *testing.T) {
	one := 5
	days := []service.BurnDayDTO{
		{Day: "2026-12-01", Ideal: 5, Remaining: &one, Scope: &one},
		{Day: "2026-12-02", Ideal: 0},
	}
	svg := string(BurndownSVGLang(i18n.DefaultLng, days))
	if !strings.Contains(svg, `class="remaining-dot"`) || !strings.Contains(svg, `class="ideal"`) {
		t.Fatalf("одна точка без маркера: %s", svg)
	}
	two := 4
	days[1].Remaining, days[1].Scope = &two, &one
	if strings.Contains(string(BurndownSVGLang(i18n.DefaultLng, days)), "remaining-dot") {
		t.Fatal("маркер нужен только при одной точке")
	}
	if !strings.Contains(string(BurndownSVGLang(i18n.DefaultLng, nil)), "muted") {
		t.Fatal("ноль точек — по-прежнему заглушка")
	}
}
