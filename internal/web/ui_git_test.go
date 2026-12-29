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
	"github.com/menkar-dev/doska/internal/github/githubtest"
	"github.com/menkar-dev/doska/internal/gitserver"
	"github.com/menkar-dev/doska/internal/gitserver/gitservertest"
	"github.com/menkar-dev/doska/internal/service"
)

// The Git settings against the stub GitHub; screenshots go to GIT_SHOTS.
func TestBrowserGitServers(t *testing.T) {
	uiTest(t, func(u *U) {
		world := gitservertest.New(githubtest.Token)
		stub := githubtest.Start(u.t, world)
		svc := service.New(u.st)
		svc.Git().UseServers(hubKey, github.New(stub.URL))
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			u.Fatalf("listen: %v", err)
		}
		h, err := newEnrollingHandlerWith(u.st, svc, Config{Token: u.token, AllowedHosts: []string{ln.Addr().String()}})
		if err != nil {
			u.Fatalf("handler: %v", err)
		}
		srv := httptest.NewUnstartedServer(h)
		srv.Listener.Close()
		srv.Listener = ln
		srv.Start()
		u.t.Cleanup(srv.Close)
		u.srv, u.base = srv, srv.URL
		poll := func() { svc.Git().Poll(context.Background()) }
		set := func(fn func()) {
			world.Lock()
			defer world.Unlock()
			fn()
		}

		u.login()
		u.project("garden", "Greenhouse")
		u.project("meteo", "Weather station")
		issue := u.task("garden", "Water by soil moisture sensor", map[string]any{"type": "story", "priority": "P1", "status": "in_progress", "estimate": 5})
		var keys []string
		for _, title := range []string{"Second watering line", "Calibrate the light sensor"} {
			keys = append(keys, u.task("garden", title, map[string]any{"status": "in_progress", "estimate": 3}).Key)
		}

		api := world.Repo("lydia/greenhouse-api", 150)
		branch := issue.Key + "-soil-moisture"
		api.Branch(branch, 1000, "Keep the valve shut if the sensor is silent", "Moisture threshold for each bed")
		api.Pulls = []gitservertest.Pull{
			{Number: 58, Title: "Watering by the soil moisture sensor", State: gitserver.Open, Branch: branch, Head: gitservertest.SHA(1001)},
			{Number: 60, Title: "Second line " + keys[0], State: gitserver.Merged, Branch: "work", Head: gitservertest.SHA(1)},
		}
		api.Tests[gitservertest.SHA(1001)] = gitserver.Passed
		app := world.Repo("lydia/greenhouse-app", 3)
		world.Repo("lydia/greenhouse-web", 3)
		world.Repo("lydia/greenhouse-maps", 3)
		_ = app

		var hook struct{ Token string }
		report := func(repo, github string) {
			u.api("POST", "/api/v1/projects/garden/git/repos", map[string]any{}, &hook)
			var extra []string
			if github != "" {
				extra = []string{"github " + github}
			}
			if code, out := gitPost(u.t, u.base, hook.Token, gitMsg(repo, branch, true, extra, [2]string{strings.Repeat("e", 40), "Calibrate on start"})); code != 204 {
				u.Fatalf("report: %d %s", code, out)
			}
		}
		report("greenhouse-api", "lydia/greenhouse-api")
		report("valve-firmware", "")

		shots := os.Getenv("GIT_SHOTS")
		section := "#git"
		shoot := func(name, path string, prepare func()) {
			if shots == "" {
				return
			}
			os.MkdirAll(shots, 0o755)
			for _, lang := range []string{"ru", "en"} {
				u.js(`document.cookie = "`+langCookie+`=`+lang+`; path=/"`, nil)
				for _, w := range []int{1440, 390} {
					u.viewport(w, 900)
					u.open(path)
					if strings.HasPrefix(path, "/settings") {
						u.js(fmt.Sprintf(`(() => { const s = document.querySelector(%q); document.querySelectorAll(".ps-main > section").forEach((x) => { if (x !== s) x.style.display = "none"; }); window.scrollTo(0, 0); })()`, section), nil)
					}
					prepare()
					for _, theme := range []string{"light", "dark"} {
						u.dark(theme == "dark")
						u.shot(filepath.Join(shots, fmt.Sprintf("%s-%s-%d-%s.png", name, lang, w, theme)), w)
					}
					u.dark(false)
					var wide bool
					u.js(`document.documentElement.scrollWidth > window.innerWidth + 1`, &wide)
					if wide && w == 390 {
						u.Errorf("%s %s: the page is wider than the phone", name, lang)
					}
				}
			}
			u.js(`document.cookie = "`+langCookie+`=en; path=/"`, nil)
			u.viewport(1280, 800)
		}
		none := func() {}
		const page = "/settings/projects/garden"
		u.viewport(1280, 800)

		// the first visit of a global administrator: the token and the repository in one form
		shoot("empty", "/settings/projects/meteo", none)
		u.open("/settings/projects/meteo")
		u.wait("the first form", `!!document.querySelector("[data-git-add] [name=token]") && !!document.querySelector("[data-git-add] [name=repo]")`)
		// a project with repositories of the hook asks for the token alone
		shoot("token-alone", page, none)
		u.open(page)
		u.wait("the token alone", `!!document.querySelector("#git [data-git-save] input") && !document.querySelector("#git [name=repo]")`)
		u.fill("#git [data-git-save] input", githubtest.Token)
		u.nav(func() { u.click("#git [data-git-save] [type=submit]") })
		u.fill("[data-git-add] [name=repo]", "https://github.com/lydia/greenhouse-api")
		u.nav(func() { u.click("[data-git-add] [type=submit]") })
		poll()
		u.open(page)
		u.wait("one row from both", `document.querySelectorAll("[data-git-repo]").length === 2 && !!document.querySelector("[data-git-repo] .st-passed")`)
		if strings.Contains(u.jsStr(`document.documentElement.outerHTML`), hubToken) {
			u.Errorf("the token is on the page")
		}
		for _, name := range []string{"greenhouse-app", "greenhouse-web"} {
			u.fill("[data-git-add] [name=repo]", "lydia/"+name)
			u.nav(func() { u.click("[data-git-add] [type=submit]") })
		}
		poll()
		shoot("filled", page, none)

		wrong := func() {
			u.fill("[data-git-add] [name=repo]", "lydia/grenhouse-web")
			u.click("[data-git-add] [type=submit]")
			u.wait("refused under the field", `!document.querySelector("[data-git-add] .git-err").hidden`)
		}
		u.open(page)
		wrong()
		shoot("add-error", page, wrong)
		shoot("script", page, func() { u.js(`document.querySelector(".git-more").open = true`, nil) })

		set(func() {
			delete(world.Repos, "lydia/greenhouse-app")
			world.Denied[gitserver.PermRuns] = true
			api.Pulls[0].Head = gitservertest.SHA(1000)
		})
		poll()
		u.api("POST", "/api/v1/projects/garden/git/repos", map[string]any{"repo": "lydia/greenhouse-maps"}, nil)
		u.open(page)
		u.wait("the states", `document.querySelectorAll("[data-git-repo] .st-failed").length === 1 && !!document.querySelector(".git-note") && !!document.querySelector("[data-git-repo] .st-old")`)
		shoot("errors", page, none)
		u.open("/settings/workspace")
		u.wait("the permission that lacks", `!!document.querySelector("[data-git-server] .st-when") && document.querySelectorAll(".git-perm .st-failed").length === 1`)
		section = "#git-servers"
		shoot("token-partial", "/settings/workspace", none)

		set(func() {
			delete(world.Denied, gitserver.PermRuns)
			api.Pulls[0].Head = gitservertest.SHA(1001)
		})
		u.open("/settings/workspace")
		u.nav(func() { u.click("[data-git-check]") })
		u.wait("repaired", `!!document.querySelector("[data-git-server] .git-tok .st-passed")`)
		shoot("token-works", "/settings/workspace", none)

		poll()
		u.open("/browse/" + issue.Key)
		u.wait("the branch and its pull request", `document.querySelector(".yt-code .cd-br + .cd-pr a").textContent === "#58" && !!document.querySelector(".cd-pr .st-passed")`)
		section = ""
		shoot("issue", "/browse/"+issue.Key, none)

		set(func() { world.Mode = "token" })
		poll()
		section = "#git"
		u.open(page)
		u.wait("the refused token", `!!document.querySelector(".git-note a[href='/settings/workspace#git-servers']")`)
		shoot("token-refused", page, none)
		section = "#git-servers"
		shoot("token-refused-workspace", "/settings/workspace", none)

		set(func() { world.Mode = "" })
		u.open("/settings/workspace")
		u.clickJS("[data-git-drop]")
		u.nav(func() { u.clickJS("[data-git-drop]") })
		u.wait("no token", `!document.querySelector("[data-git-drop]") && !!document.querySelector("[data-git-save] input")`)
		shoot("token-none", "/settings/workspace", none)

		u.open(page)
		u.wait("the rows stay", `document.querySelectorAll("[data-git-repo]").length >= 4`)
		u.nav(func() { u.clickJS("[data-git-repo] [data-git-remove]") })
		u.wait("one row less", `document.querySelectorAll("[data-git-repo]").length >= 3`)
	})
}
