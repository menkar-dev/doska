//go:build ui

package web

import (
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/github"
	"github.com/menkar-dev/doska/internal/service"
)

// screenshots go to GIT_SHOTS
func TestBrowserGitDOSKA281(t *testing.T) {
	uiTest(t, func(u *U) {
		stub := &hubStub{}
		svc := service.New(u.st)
		svc.Git().UseGitHub(github.New(stub.start(u.t)), hubKey)
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			u.Fatalf("listen: %v", err)
		}
		h, err := newEnrollingHandlerWith(u.st, svc, nil, Config{Token: u.token, AllowedHosts: []string{ln.Addr().String()}})
		if err != nil {
			u.Fatalf("handler: %v", err)
		}
		srv := httptest.NewUnstartedServer(h)
		srv.Listener.Close()
		srv.Listener = ln
		srv.Start()
		u.t.Cleanup(srv.Close)
		u.srv, u.base = srv, srv.URL

		u.login()
		u.project("garden", "Greenhouse")
		var keys []string
		titles := []string{"Water by soil moisture sensor", "Second watering line", "Calibrate the light sensor", "Bed screen on the phone", "Import the plant list"}
		for _, title := range titles {
			keys = append(keys, u.task("garden", title, map[string]any{"status": "in_progress", "estimate": 3}).Key)
		}
		main := u.task("garden", titles[0]+" again", map[string]any{"type": "story", "priority": "P1", "status": "in_progress", "estimate": 5})

		var v struct{ Token string }
		u.api("POST", "/api/v1/projects/garden/git/repos", map[string]any{}, &v)
		report := func(body string) {
			if code, out := gitPost(u.t, u.base, v.Token, body); code != 204 {
				u.Fatalf("report: %d %s", code, out)
			}
		}
		branch := main.Key + "-soil-moisture"
		report(gitMsg("greenhouse-api", branch, true, []string{"github lydia/greenhouse-api"},
			[2]string{"a41f9c2" + strings.Repeat("1", 33), "Moisture threshold for each bed"}, [2]string{"7be03d8" + strings.Repeat("2", 33), "Keep the valve shut if the sensor is silent"}))
		sha := func(c string) string { return strings.Repeat(c, 40) }
		const repo = "lydia/greenhouse-api"
		pulls := []string{hubPull(58, "open", "", "Watering by the soil moisture sensor", branch, repo, sha("a"))}
		for i, p := range []struct{ state, merged, head string }{{"open", "", "a"}, {"open", "", "b"}, {"open", "", "c"},
			{"closed", "2026-12-28T10:00:00Z", "a"}, {"closed", "", "a"}} {
			pulls = append(pulls, hubPull(60+i, p.state, p.merged, titles[i]+" "+keys[i], "work", repo, sha(p.head)))
		}
		stub.pulls.Store("[" + strings.Join(pulls, ",") + "]")

		shots := os.Getenv("GIT_SHOTS")
		shoot := func(name, path string, prepare func(), widths ...int) {
			if shots == "" {
				return
			}
			os.MkdirAll(shots, 0o755)
			for _, lang := range []string{"ru", "en"} {
				u.js(`document.cookie = "`+langCookie+`=`+lang+`; path=/"`, nil)
				u.viewport(1280, 800)
				u.open(path)
				prepare()
				for _, w := range widths {
					for _, theme := range []string{"light", "dark"} {
						u.dark(theme == "dark")
						u.shot(filepath.Join(shots, fmt.Sprintf("%s-%s-%d-%s.png", name, lang, w, theme)), w)
					}
				}
				u.dark(false)
			}
			u.js(`document.cookie = "`+langCookie+`=en; path=/"`, nil)
			u.viewport(1280, 800)
		}
		section := func() {
			u.js(`document.querySelectorAll(".ps-main > section:not(#git)").forEach((s) => { s.style.display = "none"; })`, nil)
			u.js(`document.querySelector("#git").scrollIntoView()`, nil)
		}
		u.viewport(1280, 800)

		u.open("/settings/projects/garden")
		u.wait("off by default", `!document.querySelector("[data-gh-check]").checked && document.querySelector("[data-gh-body]").hidden`)
		u.clickJS("[data-gh-check]")
		u.wait("the token field", `!document.querySelector("[data-gh-body]").hidden && !!document.querySelector("[data-gh-form] input[type=password]")`)
		u.fill("[data-gh-form] input", hubToken)
		u.nav(func() { u.click("[data-gh-form] button") })
		u.wait("saved", `document.querySelector("[data-gh-check]").checked && !!document.querySelector("[data-gh-replace]") && document.querySelector("[data-gh-form]").hidden`)
		u.wait("the suggestion waits", `document.querySelector("[data-gh-repo] input").value === "lydia/greenhouse-api" && !!document.querySelector("[data-gh-repo] .st-when")`)
		shoot("pr-settings-confirm", "/settings/projects/garden", section, 1440, 390)
		u.open("/settings/projects/garden")
		u.nav(func() { u.click("[data-gh-repo] button") })
		u.wait("confirmed", `!document.querySelector("[data-gh-repo] .st-when")`)
		svc.Git().Poll(context.Background())

		u.open("/browse/" + main.Key)
		u.wait("the pull request under its branch", `document.querySelector(".yt-code .cd-br + .cd-pr a").textContent === "#58" && document.querySelector(".cd-pr .st-open") && document.querySelector(".cd-pr .st-passed").getAttribute("href") === "https://github.com/lydia/greenhouse-api/pull/58/checks"`)
		shoot("pr-issue", "/browse/"+main.Key, func() {}, 1440, 390)

		u.open("/?project=garden")
		u.wait("the marks", `["passed", "failed", "running", "merged", "closed"].every((s) => document.querySelector(".board .card .git-m.git-" + s))`)
		shoot("pr-board", "/?project=garden", func() {}, 1440)
		u.open("/settings/projects/garden")
		u.wait("updated", `!!document.querySelector("[data-gh-repo] .st-passed")`)
		if strings.Contains(u.jsStr(`document.documentElement.outerHTML`), hubToken) {
			u.Errorf("the token is on the page")
		}
		shoot("pr-settings", "/settings/projects/garden", section, 1440, 390)

		stub.mode.Store("token")
		svc.Git().Poll(context.Background())
		u.open("/settings/projects/garden")
		u.wait("the error", `!!document.querySelector(".git-gh-row .st-failed") && !!document.querySelector("[data-gh-repo] .st-failed") && !!document.querySelector("[data-gh-repo] .st-when")`)
		shoot("pr-settings-error", "/settings/projects/garden", section, 1440, 390)
		u.open("/browse/" + main.Key)
		u.wait("old data says its time", `!!document.querySelector(".yt-code .cd-stale .st-when")`)
		shoot("pr-issue-stale", "/browse/"+main.Key, func() {}, 1440)

		u.open("/settings/projects/garden")
		u.clickJS("[data-gh-check]")
		u.wait("off", `!document.querySelector("[data-gh-check]").checked && !document.querySelector("[data-gh-replace]")`)
		u.open("/browse/" + main.Key)
		u.wait("gone", `!document.querySelector(".yt-code .cd-pr") && !!document.querySelector(".yt-code .cd-br")`)
	})
}
