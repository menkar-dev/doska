//go:build ui

package web

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
)

func TestBrowserCreateFormOfTypes(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("ty", "Types")
		u.project("tz", "Narrow")
		u.login()
		ctx := issue.WithPrincipal(context.Background(), &issue.Principal{Admin: true, Name: "owner", Author: "owner"})
		svc := service.New(u.st)
		name, level := "Initiative", issue.LevelTop
		if _, err := svc.Types().Create(ctx, service.IssueTypeInputDTO{Name: &name, Level: &level}); err != nil {
			t.Fatal(err)
		}
		all := []string{"task", "bug", "story", "epic", "subtask", "initiative"}
		if _, err := svc.Types().SetProject(ctx, "ty", service.ProjectTypesInputDTO{ProjectTypesDTO: service.ProjectTypesDTO{Types: all}}); err != nil {
			t.Fatal(err)
		}
		set := service.ProjectTypesInputDTO{ProjectTypesDTO: service.ProjectTypesDTO{Types: []string{"story", "initiative"}, Default: "story"}}
		if _, err := svc.Types().SetProject(ctx, "tz", set); err != nil {
			t.Fatal(err)
		}
		u.viewport(1440, 900)
		u.open("/activity")
		u.clickUntil("header.top [data-new=issue]", "диалог", `document.querySelector("#dlg-issue").open`)
		pick := func(field, value string) {
			u.js(`(() => { const s = document.querySelector("#dlg-issue select[name=`+field+`]"); s.value = "`+value+`"; s.dispatchEvent(new Event("change", { bubbles: true })); })()`, nil)
		}
		const offered = `[...document.querySelector("#dlg-issue select[name=type]").options].filter((o) => !o.disabled).map((o) => o.value).join()`
		pick("project", "ty")
		if got := u.jsStr(offered); got != "task,bug,story,epic,subtask,initiative" {
			u.Errorf("types: %s", got)
		}
		u.click("#dlg-issue [data-create-more]")
		pick("type", "initiative")
		if u.seen("#dlg-issue [data-create-parent]") {
			u.Errorf("a type of the epic level asks for a parent")
		}
		pick("project", "tz")
		if got := u.jsStr(offered); got != "story,initiative" {
			u.Errorf("types of the set: %s", got)
		}
		const chosen = `document.querySelector("#dlg-issue select[name=type]").value`
		if got := u.jsStr(chosen); got != "initiative" {
			u.Errorf("a type both projects have is kept: %s", got)
		}
		pick("project", "ty")
		pick("type", "bug")
		pick("project", "tz")
		if got := u.jsStr(chosen); got != "story" {
			u.Errorf("default of the project: %s", got)
		}
	})
}
