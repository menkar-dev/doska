package view

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// BurndownSVGLang рисует burndown простым SVG: идеальная линия пунктиром,
// остаток — ступенькой, объём — тонкой линией сверху. Без JS.
func BurndownSVGLang(lang string, days []service.BurnDayDTO) template.HTML {
	if len(days) == 0 {
		return template.HTML(`<p class="muted small">` + store.Esc(i18n.Tr(lang, "burn.empty")) + `</p>`)
	}
	const w, h, l, r, t, b = 640.0, 220.0, 36.0, 10.0, 10.0, 28.0
	top := 1
	for _, d := range days {
		top = max(top, int(d.Ideal+0.5))
		if d.Scope != nil {
			top = max(top, *d.Scope)
		}
	}
	x := func(i int) float64 {
		if len(days) == 1 {
			return l
		}
		return l + float64(i)*(w-l-r)/float64(len(days)-1)
	}
	y := func(v float64) float64 { return t + (h-t-b)*(1-v/float64(top)) }
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg class="burndown" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, store.Esc(i18n.Tr(lang, "burn.aria")))
	// Оси и сетка: 0, половина, верх.
	for _, v := range []int{0, top / 2, top} {
		fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="grid"/><text x="%.1f" y="%.1f" class="ax" text-anchor="end">%d</text>`,
			l, y(float64(v)), w-r, y(float64(v)), l-4, y(float64(v))+4, v)
	}
	step := max(1, len(days)/7)
	for i, d := range days {
		if i%step == 0 || i == len(days)-1 {
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" class="ax" text-anchor="middle">%s</text>`, x(i), h-8, d.Day[8:10]+"."+d.Day[5:7])
		}
	}
	fmt.Fprintf(&sb, `<polyline class="ideal" points="%.1f,%.1f %.1f,%.1f"/>`, x(0), y(days[0].Ideal), x(len(days)-1), y(0))
	var scope, rem []string
	for i, d := range days {
		if d.Remaining == nil {
			continue
		}
		if len(rem) > 0 && i > 0 { // ступенька: сперва по горизонтали до дня
			rem = append(rem, fmt.Sprintf("%.1f,%s", x(i), strings.Split(rem[len(rem)-1], ",")[1]))
			scope = append(scope, fmt.Sprintf("%.1f,%s", x(i), strings.Split(scope[len(scope)-1], ",")[1]))
		}
		rem = append(rem, fmt.Sprintf("%.1f,%.1f", x(i), y(float64(*d.Remaining))))
		scope = append(scope, fmt.Sprintf("%.1f,%.1f", x(i), y(float64(*d.Scope))))
	}
	if len(rem) > 0 {
		fmt.Fprintf(&sb, `<polyline class="scope" points="%s"/>`, strings.Join(scope, " "))
		fmt.Fprintf(&sb, `<polyline class="remaining" points="%s"/>`, strings.Join(rem, " "))
		if len(rem) == 1 { // polyline из одной точки ничего не рисует
			xy := strings.Split(rem[0], ",")
			fmt.Fprintf(&sb, `<circle class="remaining-dot" cx="%s" cy="%s" r="4"/>`, xy[0], xy[1])
		}
		last := days[0]
		for _, d := range days {
			if d.Remaining != nil {
				last = d
			}
		}
		fmt.Fprintf(&sb, `<title>%s</title>`, store.Esc(i18n.Tr(lang, "burn.title", *last.Remaining, *last.Scope)))
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}
