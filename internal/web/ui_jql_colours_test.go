//go:build ui

package web

import (
	"bytes"
	"encoding/base64"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const jqlColoursQuery = `type = bug AND assignee = currentUser() AND title ~ "two words" ORDER BY priority DESC`

// The coloured text as "kind:text|...", "-" for no kind.
func (u *U) jqlParts(sel string) string {
	return u.jsStr(`[...document.querySelector('` + sel + `').parentElement.querySelector(".jql-hl > span").childNodes].filter((n) => n.textContent.trim()).map((n) =>
		((n.className || "-").replace(/tok-/g, "") + ":" + n.textContent.trim())).join("|")`)
}

// The copy shows what the field holds, in the same place; the answer is "" or what is wrong.
func (u *U) jqlInStep(sel string) string {
	return u.jsStr(`(() => { const i = document.querySelector('` + sel + `'), hl = i.parentElement.querySelector(".jql-hl"), line = hl.firstChild;
		if (line.textContent.replace(/ $/, "") !== i.value.replace(/ $/, "")) return "text: " + line.textContent + " / " + i.value;
		if (i.value && getComputedStyle(i).webkitTextFillColor !== "rgba(0, 0, 0, 0)") return "both texts show";
		const a = i.getBoundingClientRect(), b = line.getBoundingClientRect(), h = hl.getBoundingClientRect();
		if (Math.abs(a.left - i.scrollLeft - b.left) > 1) return "left: " + [a.left, i.scrollLeft, b.left];
		if (Math.abs(a.width - h.width) > 1) return "width: " + [a.width, h.width];
		if (i.scrollWidth > i.clientWidth && Math.abs(i.scrollWidth - line.scrollWidth) > 2) return "text width: " + [i.scrollWidth, line.scrollWidth];
		return ""; })()`)
}

func (u *U) jqlPixels(sel string) []byte {
	var box struct{ X, Y, Width, Height float64 }
	u.js(`(() => { const r = document.querySelector('`+sel+`').parentElement.getBoundingClientRect(); return { X: r.x, Y: r.y, Width: r.width, Height: r.height }; })()`, &box)
	var out struct{ Data string }
	if err := u.p.call(u.ctx, "Page.captureScreenshot", map[string]any{"format": "png",
		"clip": map[string]any{"x": box.X, "y": box.Y, "width": box.Width, "height": box.Height, "scale": 1}}, &out); err != nil {
		u.Fatalf("screenshot: %v", err)
	}
	b, err := base64.StdEncoding.DecodeString(out.Data)
	if err != nil {
		u.Fatalf("screenshot: %v", err)
	}
	return b
}

func TestBrowserJqlColours(t *testing.T) {
	uiTest(t, func(u *U) {
		u.jqlSeed()
		u.open("/search?jql=" + url.QueryEscape(jqlColoursQuery))
		if got, want := u.jqlParts("#jql"), `field:type|operator:=|value:bug|keyword:AND|field:assignee|operator:=|function:currentUser|-:()|keyword:AND|field:title|operator:~|value:"two words"|keyword:ORDER|keyword:BY|field:priority|keyword:DESC`; got != want {
			u.Errorf("on load:\n%s\n%s want", got, want)
		}
		if bad := u.jqlInStep("#jql"); bad != "" {
			u.Errorf("on load: %s", bad)
		}
		if !u.jsBool(`document.querySelector(".jql-hl").getAttribute("aria-hidden") === "true" && document.querySelector("#jql").labels.length === 0 && !!document.querySelector("#jql").getAttribute("aria-label")`) {
			u.Errorf("the copy is not hidden from screen readers")
		}

		// The tokens around an edit keep their colours until the server answers, the text is there at once.
		u.js(jqlDelayJS, nil)
		u.js(`window.__delay = 900; const i = document.querySelector("#jql"); i.focus(); i.setSelectionRange(10, 10)`, nil)
		u.key("s")
		if got := u.jqlParts("#jql"); !strings.HasPrefix(got, "field:type|operator:=|value:bugs|keyword:AND|field:assignee|") || !strings.HasSuffix(got, "|keyword:DESC") {
			u.Errorf("before the answer: %s", got)
		}
		if bad := u.jqlInStep("#jql"); bad != "" {
			u.Errorf("before the answer: %s", bad)
		}
		u.js(`window.__delay = 0`, nil)
		u.js(`document.execCommand("undo")`, nil)
		if v := u.jsStr(`document.querySelector("#jql").value`); v != jqlColoursQuery {
			u.Errorf("undo: %q", v)
		}
		if bad := u.jqlInStep("#jql"); bad != "" {
			u.Errorf("undo: %s", bad)
		}

		u.fill("#jql", `title ~ "<img src=x onerror=document.title=1>" and 🙂 = <b>x</b>`)
		u.wait("colours of markup", `document.querySelector(".jql-hl .tok-value")?.textContent === '"<img src=x onerror=document.title=1>"'`)
		if n := u.count(".jql-hl img, .jql-hl b"); n != 0 {
			u.Errorf("typed markup became elements: %d", n)
		}
		if got := u.jqlParts("#jql"); !strings.Contains(got, "|keyword:and|field:🙂|") && !strings.Contains(got, "|keyword:and|field bad:🙂|") {
			u.Errorf("after an emoji: %s", got)
		}

		u.fill("#jql", "")
		u.click("#jql")
		for _, s := range []string{"к", "ке", "кеш"} {
			if err := u.p.call(u.ctx, "Input.imeSetComposition", map[string]any{"text": s, "selectionStart": len([]rune(s)), "selectionEnd": len([]rune(s))}, nil); err != nil {
				u.Fatalf("IME: %v", err)
			}
			if bad := u.jqlInStep("#jql"); bad != "" {
				u.Errorf("IME %q: %s", s, bad)
			}
		}
		if err := u.p.call(u.ctx, "Input.insertText", map[string]any{"text": "кеш"}, nil); err != nil {
			u.Fatalf("IME: %v", err)
		}
		if v := u.jsStr(`document.querySelector("#jql").value`); v != "кеш" {
			u.Errorf("IME: %q", v)
		}

		// Leaving before the answer must not leave the text without colours.
		u.fill("#jql", "status = done")
		u.js(`document.querySelector("#jql").blur()`, nil)
		u.wait("colours after blur", `document.querySelectorAll(".jql-hl [class^=tok-]").length === 3`)
	})
}

func TestBrowserJqlColoursError(t *testing.T) {
	uiTest(t, func(u *U) {
		u.jqlSeed()
		marked := func() string {
			return u.jsStr(`[...document.querySelectorAll(".jql-hl .tok-bad")].map((x) => x.textContent).join("|")`)
		}
		u.open("/search?jql=" + url.QueryEscape("type = bug and statsu = done"))
		if got := marked(); got != "statsu" {
			u.Errorf("on load: %q", got)
		}
		u.fill("#jql", `nosuch = "a b"`)
		u.wait("another place", `document.querySelector(".jql-hl .tok-bad")?.textContent === "nosuch"`)
		if !strings.Contains(u.jsStr(`getComputedStyle(document.querySelector(".jql-hl .tok-bad")).textDecorationLine + getComputedStyle(document.querySelector(".jql-hl .tok-bad")).textDecorationStyle`), "underlinewavy") {
			u.Errorf("the place of the error is not underlined")
		}
		u.fill("#jql", `type = "no such"`)
		u.key("Enter")
		u.wait("a whole quoted value", `document.querySelector(".jql-hl .tok-bad")?.textContent === '"no such"'`)
		u.fill("#jql", "type = ")
		u.key("Enter")
		u.wait("something missing at the end", `document.querySelector(".jql-hl > span").lastChild.className === "tok-bad" && !document.querySelector(".jql-err").hidden`)
		u.key("b")
		if got := marked(); got != "" {
			u.Errorf("the mark stays on what is typed next: %q", got)
		}
		u.fill("#jql", "type = bug")
		u.wait("no error", `document.querySelectorAll(".jql-hl .tok-value").length === 1 && !document.querySelector(".jql-hl .tok-bad")`)
	})
}

func TestBrowserJqlColoursLayout(t *testing.T) {
	shots := os.Getenv("JQL_SHOTS")
	uiTest(t, func(u *U) {
		u.jqlSeed()
		long := url.QueryEscape(strings.Repeat("summary !~ кеш AND ", 20) + "status = done")
		for _, x := range []struct {
			name, page, sel string
			w               int
			zoom            float64
		}{
			{"search", "/search?jql=", "#jql", 1280, 1},
			{"search-390", "/search?jql=", "#jql", 390, 1},
			{"search-zoom", "/search?jql=", "#jql", 1280, 2},
			{"board", "/?project=ys&jql=", "input[name=jql]", 1280, 1},
			{"board-390", "/?project=ys&jql=", "input[name=jql]", 390, 1},
			{"backlog", "/?project=ys&bq=", "input[name=bq]", 1280, 1},
		} {
			if err := u.p.call(u.ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
				"width": int(float64(x.w) / x.zoom), "height": 800, "deviceScaleFactor": x.zoom, "mobile": false}, nil); err != nil {
				u.Fatalf("viewport: %v", err)
			}
			u.open(x.page + long)
			if u.count(x.sel) != 1 || !u.jsBool(`document.querySelector('`+x.sel+`').checkVisibility()`) {
				u.Errorf("%s: no field", x.name)
				continue
			}
			if bad := u.jqlInStep(x.sel); bad != "" {
				u.Errorf("%s, start: %s", x.name, bad)
			}
			u.js(`(() => { const i = document.querySelector('`+x.sel+`'); i.focus(); i.setSelectionRange(i.value.length, i.value.length); })()`, nil)
			u.key("x")
			u.wait(x.name+": scrolled", `document.querySelector('`+x.sel+`').scrollLeft > 100`)
			u.wait(x.name+": the copy follows", `(() => { const i = document.querySelector('`+x.sel+`'); return Math.abs(new DOMMatrix(getComputedStyle(i.parentElement.querySelector(".jql-hl > span")).transform).e + i.scrollLeft) < 1; })()`)
			if bad := u.jqlInStep(x.sel); bad != "" {
				u.Errorf("%s, end: %s", x.name, bad)
			}
			if u.jsBool(`document.documentElement.scrollWidth > innerWidth + 1`) {
				u.Errorf("%s: the page scrolls sideways", x.name)
			}

			// without the colours the copy and the field's own text are the same picture
			u.open(x.page + url.QueryEscape(jqlColoursQuery))
			u.js(`document.querySelectorAll(".jql-hl [class]").forEach((s) => { s.className = ""; })`, nil)
			copied := u.jqlPixels(x.sel)
			u.js(`(() => { const i = document.querySelector('`+x.sel+`'); i.classList.remove("lit"); i.parentElement.querySelector(".jql-hl").style.visibility = "hidden"; })()`, nil)
			own := u.jqlPixels(x.sel)
			if shots != "" {
				os.MkdirAll(shots, 0o755)
				os.WriteFile(filepath.Join(shots, "a-"+x.name+"-copy.png"), copied, 0o644)
				os.WriteFile(filepath.Join(shots, "a-"+x.name+"-own.png"), own, 0o644)
			}
			if n := pixelsApart(u, copied, own); n > 0 {
				u.Errorf("%s: the copy is off the text, %d pixels differ", x.name, n)
			}
		}

		u.viewport(1280, 800)
		u.open("/search?jql=" + url.QueryEscape(strings.Replace(jqlColoursQuery, "type", "statsu", 1)))
		u.js(`(() => { const i = document.querySelector("#jql"); i.focus(); i.setSelectionRange(13, 27); })()`, nil)
		for _, dark := range []bool{false, true} {
			u.dark(dark)
			if bad := u.jsStr(`(() => { const c = document.createElement("canvas").getContext("2d", { willReadFrequently: true });
				const rgb = (...layers) => { c.clearRect(0, 0, 1, 1); for (const l of layers) { c.fillStyle = l; c.fillRect(0, 0, 1, 1); } return [...c.getImageData(0, 0, 1, 1).data].slice(0, 3); };
				const lum = (p) => p.map((v) => v / 255).map((v) => v <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((s, v, i) => s + v * [.2126, .7152, .0722][i], 0);
				const panel = getComputedStyle(document.querySelector(".search-page .yt-query")).backgroundColor, seen = {}, out = [];
				for (const s of document.querySelectorAll(".jql-hl [class^=tok-]")) {
					const st = getComputedStyle(s), kind = s.classList[0], bg = lum(rgb(panel, st.backgroundColor)), fg = lum(rgb(st.color));
					const ratio = (Math.max(bg, fg) + .05) / (Math.min(bg, fg) + .05);
					if (ratio < 4.5) out.push(kind + " " + ratio.toFixed(2));
					seen[kind] = st.color;
				}
				if (Object.keys(seen).length !== 5 || new Set(Object.values(seen)).size !== 5) out.push("colours " + JSON.stringify(seen));
				return out.join(", "); })()`); bad != "" {
				u.Errorf("dark %v: %s", dark, bad)
			}
			if shots != "" {
				os.MkdirAll(shots, 0o755)
				name := map[bool]string{false: "light", true: "dark"}[dark]
				u.shot(filepath.Join(shots, "search-"+name+".png"), 1100)
				u.shot(filepath.Join(shots, "search-390-"+name+".png"), 390)
			}
		}
	})
}

// A letter a pixel aside differs by much more than its smoothing does.
func pixelsApart(u *U, a, b []byte) int {
	x, err := png.Decode(bytes.NewReader(a))
	if err != nil {
		u.Fatalf("png: %v", err)
	}
	y, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		u.Fatalf("png: %v", err)
	}
	if x.Bounds() != y.Bounds() {
		u.Fatalf("pictures of different size: %v and %v", x.Bounds(), y.Bounds())
	}
	n := 0
	for i := x.Bounds().Min.X; i < x.Bounds().Max.X; i++ {
		for j := x.Bounds().Min.Y; j < x.Bounds().Max.Y; j++ {
			if p, q := color.GrayModel.Convert(x.At(i, j)).(color.Gray).Y, color.GrayModel.Convert(y.At(i, j)).(color.Gray).Y; max(p, q)-min(p, q) > 100 {
				n++
			}
		}
	}
	return n
}
