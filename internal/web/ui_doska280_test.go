//go:build ui

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// screenshots go to GIT_SHOTS
func TestBrowserGitDOSKA280(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.project("garden", "Greenhouse")
		main := u.task("garden", "Water by soil moisture sensor", map[string]any{"type": "story", "priority": "P1", "status": "in_progress", "estimate": 5})
		u.task("garden", "Temperature chart for a week", map[string]any{"estimate": 3})
		u.task("garden", "Calibrate the light sensor", map[string]any{"type": "bug", "status": "in_progress", "estimate": 3})
		shots := os.Getenv("GIT_SHOTS")
		shot := func(name string, widths ...int) {
			if shots == "" {
				return
			}
			os.MkdirAll(shots, 0o755)
			for _, lang := range []string{"ru", "en"} {
				u.js(`document.cookie = "`+langCookie+`=`+lang+`; path=/"`, nil)
				u.open(u.jsStr(`location.pathname`))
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
			u.open(u.jsStr(`location.pathname`))
		}
		u.viewport(1280, 800)

		// an administrator of a project without repositories is offered to connect one
		u.open("/browse/" + main.Key)
		u.wait("connect", `document.querySelector(".yt-code .cd-empty a")?.getAttribute("href") === "/settings/projects/garden#git"`)

		u.open("/settings/projects/garden")
		u.clickJS("[data-git-token]")
		u.wait("token shown", `document.querySelector("[data-git-reveal] code").textContent.startsWith("dsg_")`)
		token := u.jsStr(`document.querySelector("[data-git-reveal] code").textContent`)
		report := func(token, body string) {
			if code, out := gitPost(u.t, u.base, token, body); code != 204 {
				u.Fatalf("report: %d %s", code, out)
			}
		}
		report(token, "doska-git 1\nrepo greenhouse-api\nhost lydia-laptop\n")
		var more struct{ Token string }
		u.api("POST", "/api/v1/projects/garden/git/repos", map[string]any{}, &more)
		report(more.Token, "doska-git 1\nrepo greenhouse-docs\nhost lydia-laptop\n")
		u.open("/browse/" + main.Key)
		u.wait("waits for a branch", `document.querySelector(".yt-code .cd-empty code")?.textContent === "`+main.Key+`"`)

		branch := main.Key + "-soil-moisture"
		var commits [][2]string
		for i, title := range []string{"Moisture threshold for each bed", "Keep the valve shut if the sensor is silent", "Read the sensor once a minute", "Average of three readings", "Draft of the watering rule <b>not bold</b>"} {
			commits = append(commits, [2]string{fmt.Sprintf("%07x%033x", 0xa41f9c2+i*0x31c07, i), title})
		}
		report(token, gitMsg("greenhouse-api", branch, true, nil, commits...))
		u.open("/browse/" + main.Key)
		u.wait("three commits and the fold", `document.querySelectorAll(".yt-code .cd-repo > .cd-list > li").length === 3 && document.querySelector(".yt-code .cd-more summary").textContent.trim() === "2 more"`)
		u.wait("branch", `document.querySelector(".yt-code .cd-br code").textContent === `+jsq(branch)+` && document.querySelector(".yt-code .cd-n").textContent === "5 commits"`)
		if !u.jsBool(`!document.querySelector(".yt-code .t b") && !!document.querySelector("[data-copy-branch]")`) {
			u.Errorf("a commit title became markup, or there is no copy button")
		}
		if side := u.jsInt(`(u => u)(document.documentElement.scrollWidth - document.documentElement.clientWidth)`); side > 0 {
			u.Errorf("the page scrolls sideways by %d", side)
		}
		shot("issue", 1440, 390)

		u.open("/?project=garden")
		u.wait("the mark on the one card", `document.querySelectorAll(".board .card .git-m").length === 1 && !!document.querySelector('.card[data-id="`+fmt.Sprint(main.ID)+`"] .git-m')`)
		shot("board", 1440)

		u.open("/settings/projects/garden")
		u.wait("two repositories", `document.querySelectorAll("#git [data-git-repo]").length === 2 && document.querySelector("#git").textContent.includes("waiting for the first commit")`)
		if shots != "" {
			// the new section alone, as in the mock-up
			for _, lang := range []string{"ru", "en"} {
				u.js(`document.cookie = "`+langCookie+`=`+lang+`; path=/"`, nil)
				u.viewport(1280, 800)
				u.open("/settings/projects/garden")
				u.clickJS("#git .git-off summary")
				u.js(`document.querySelectorAll(".ps-main > section:not(#git)").forEach((s) => { s.style.display = "none"; })`, nil)
				u.js(`document.querySelector("#git").scrollIntoView()`, nil)
				for _, w := range []int{1440, 390} {
					for _, theme := range []string{"light", "dark"} {
						u.dark(theme == "dark")
						u.shot(filepath.Join(shots, fmt.Sprintf("settings-%s-%d-%s.png", lang, w, theme)), w)
					}
				}
				u.dark(false)
			}
			u.viewport(1280, 800)
			u.open("/settings/projects/garden")
		}
		u.clickJS(`#git [data-git-repo] [data-git-remove]`)
		u.wait("removed", `document.querySelectorAll("#git [data-git-repo]").length === 1`)
		u.open("/browse/" + main.Key)
		u.wait("the commits went with it", `!document.querySelector(".yt-code .cd-repo") && !!document.querySelector(".yt-code .cd-empty")`)
		if strings.Contains(u.jsStr(`document.body.textContent`), token) {
			u.Errorf("the token is on the page")
		}
	})
}
