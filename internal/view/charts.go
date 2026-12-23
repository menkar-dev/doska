package view

import (
	"fmt"
	"html/template"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Графики отчётов — SVG без JS; всё из данных (имена спринтов, версий) экранируется.

func shortName(v string, n int) string {
	if utf8.RuneCountInString(v) <= n {
		return v
	}
	return string([]rune(v)[:n-1]) + "…"
}

// VelocitySVG — график на английском (язык по умолчанию); страницы зовут velocitySVGLang.
func VelocitySVG(v *service.VelocityDTO) template.HTML { return VelocitySVGLang(i18n.DefaultLng, v) }

func VelocitySVGLang(lang string, v *service.VelocityDTO) template.HTML {
	if v == nil || len(v.Sprints) == 0 {
		return template.HTML(`<p class="muted small">` + store.Esc(i18n.Tr(lang, "vel.empty")) + `</p>`)
	}
	const w, h, l, r, t, b = 640.0, 220.0, 36.0, 10.0, 10.0, 34.0
	top := 1
	for _, sp := range v.Sprints {
		top = max(top, sp.Committed, sp.Done, sp.Scope)
	}
	y := func(val float64) float64 { return t + (h-t-b)*(1-val/float64(top)) }
	slot := (w - l - r) / float64(len(v.Sprints))
	bw := math.Min(28, slot/3)
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg class="chart velocity" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, store.Esc(i18n.Tr(lang, "vel.aria")))
	for _, val := range []int{0, top / 2, top} {
		fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="grid"/><text x="%.1f" y="%.1f" class="ax" text-anchor="end">%d</text>`,
			l, y(float64(val)), w-r, y(float64(val)), l-4, y(float64(val))+4, val)
	}
	for i, sp := range v.Sprints {
		cx := l + slot*(float64(i)+0.5)
		title := i18n.Tr(lang, "vel.title", sp.Name, sp.Committed, sp.Done)
		if sp.CarriedOverTasks > 0 {
			title += i18n.Tr(lang, "vel.carried", sp.CarriedOver, sp.CarriedOverTasks)
		}
		fmt.Fprintf(&sb, `<g><title>%s</title>`, store.Esc(title))
		fmt.Fprintf(&sb, `<rect class="committed" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, cx-bw-1, y(float64(sp.Committed)), bw, y(0)-y(float64(sp.Committed)))
		fmt.Fprintf(&sb, `<rect class="done" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, cx+1, y(float64(sp.Done)), bw, y(0)-y(float64(sp.Done)))
		if sp.CarriedOver > 0 { // над сделанным: вместе — объём спринта
			fmt.Fprintf(&sb, `<rect class="carried" x="%.1f" y="%.1f" width="%.1f" height="%.1f"/>`, cx+1, y(float64(sp.Done+sp.CarriedOver)), bw, y(0)-y(float64(sp.CarriedOver)))
		}
		fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" class="ax" text-anchor="middle">%s</text></g>`, cx, h-14, store.Esc(shortName(sp.Name, 14)))
	}
	if v.Average > 0 {
		fmt.Fprintf(&sb, `<line class="avg" x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"><title>%s</title></line>`, l, y(v.Average), w-r, y(v.Average), store.Esc(i18n.Tr(lang, "vel.avg", fmt.Sprintf("%.1f", v.Average))))
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}

// FlowLabelUI — подпись категории потока на странице: имя статуса процесса, у «ждёт» (в процессе
// их несколько) — подпись категории.
func FlowLabelUI(lang string, names i18n.Names, c string) string {
	if v, ok := names[c]; ok {
		return v
	}
	return i18n.Tr(lang, "cat."+c)
}

func FlowSVG(f *service.FlowDTO) template.HTML {
	return FlowSVGLang(i18n.DefaultLng, f, i18n.FallbackNames(i18n.DefaultLng))
}

func FlowSVGLang(lang string, f *service.FlowDTO, names i18n.Names) template.HTML {
	if f == nil || len(f.Days) == 0 {
		return template.HTML(`<p class="muted small">` + store.Esc(i18n.Tr(lang, "flow.empty")) + `</p>`)
	}
	const w, h, l, r, t, b = 640.0, 240.0, 40.0, 10.0, 10.0, 28.0
	top := 1
	for _, d := range f.Days {
		sum := 0
		for _, c := range service.FlowCats {
			sum += d.Values[c]
		}
		top = max(top, sum)
	}
	n := len(f.Days)
	x := func(i int) float64 {
		if n == 1 {
			return l + (w-l-r)/2
		}
		return l + float64(i)*(w-l-r)/float64(n-1)
	}
	y := func(v int) float64 { return t + (h-t-b)*(1-float64(v)/float64(top)) }
	unit := i18n.Tr(lang, "flow.unit_tasks")
	if f.Unit == "points" {
		unit = "SP"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg class="chart cfd" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, w, h, store.Esc(i18n.Tr(lang, "flow.aria", unit)))
	// Приблизительные дни (восстановлены по датам создания и закрытия) — фоном.
	lastApprox := -1
	for i, d := range f.Days {
		if d.Approx {
			lastApprox = i
		}
	}
	if lastApprox >= 0 {
		fmt.Fprintf(&sb, `<rect class="approx" x="%.1f" y="%.1f" width="%.1f" height="%.1f"><title>%s</title></rect>`,
			l, t, math.Max(2, x(lastApprox)-l), h-t-b, store.Esc(i18n.Tr(lang, "flow.approx", f.Days[lastApprox].Day)))
	}
	lower := make([]int, n)
	for _, c := range service.FlowCats {
		upper := make([]int, n)
		for i, d := range f.Days {
			upper[i] = lower[i] + d.Values[c]
		}
		var pts []string
		for i := 0; i < n; i++ {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", x(i), y(upper[i])))
		}
		for i := n - 1; i >= 0; i-- {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", x(i), y(lower[i])))
		}
		if n == 1 { // один день — полоска
			pts = []string{fmt.Sprintf("%.1f,%.1f", x(0)-4, y(upper[0])), fmt.Sprintf("%.1f,%.1f", x(0)+4, y(upper[0])),
				fmt.Sprintf("%.1f,%.1f", x(0)+4, y(lower[0])), fmt.Sprintf("%.1f,%.1f", x(0)-4, y(lower[0]))}
		}
		last := f.Days[n-1].Values[c]
		fmt.Fprintf(&sb, `<polygon class="c-%s" points="%s"><title>%s: %d %s (%s)</title></polygon>`,
			c, strings.Join(pts, " "), store.Esc(FlowLabelUI(lang, names, c)), last, store.Esc(unit), f.Days[n-1].Day)
		lower = upper
	}
	for _, v := range []int{0, top / 2, top} {
		fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="grid"/><text x="%.1f" y="%.1f" class="ax" text-anchor="end">%d</text>`,
			l, y(v), w-r, y(v), l-4, y(v)+4, v)
	}
	step := max(1, n/7)
	for i, d := range f.Days {
		if i%step == 0 || i == n-1 {
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" class="ax" text-anchor="middle">%s</text>`, x(i), h-8, d.Day[8:10]+"."+d.Day[5:7])
		}
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}

// RelBarSVG — полоса релиза: доли категорий слева направо.
func RelBarSVG(rp service.ReleaseProgressDTO) template.HTML {
	return RelBarSVGLang(i18n.DefaultLng, rp, i18n.FallbackNames(i18n.DefaultLng))
}

func RelBarSVGLang(lang string, rp service.ReleaseProgressDTO, names i18n.Names) template.HTML {
	if len(rp.Cats) == 0 {
		return template.HTML(`<span class="muted small">` + store.Esc(i18n.Tr(lang, "relbar.empty")) + `</span>`)
	}
	var sb strings.Builder
	sb.WriteString(`<svg class="relbar" viewBox="0 0 100 8" preserveAspectRatio="none" role="img" aria-label="` + store.Esc(i18n.Tr(lang, "relbar.aria")) + `">`)
	x := 0.0
	for _, c := range rp.Cats {
		w := float64(c.Pct)
		if w <= 0 {
			continue
		}
		fmt.Fprintf(&sb, `<rect class="c-%s" x="%.1f" y="0" width="%.1f" height="8"><title>%s</title></rect>`,
			c.Category, x, w, store.Esc(i18n.TrnWith(lang, "relbar.title", nil, c.Tasks, FlowLabelUI(lang, names, c.Category), c.Points)))
		x += w
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String())
}
