//go:build ui

package web

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func (u *U) runnerCall(token, verb string, run int64, body string) {
	resp, out := do(u.t, "POST", fmt.Sprintf("%s/api/v1/runner/runs/%d/%s", u.base, run, verb), body, bearer(token), header("Content-Type", "application/json"))
	if resp.StatusCode != 200 {
		u.Fatalf("%s: %d %s", verb, resp.StatusCode, out)
	}
}

func (u *U) runnerRun(token string) int64 {
	_, out := do(u.t, "GET", u.base+"/api/v1/runner/runs", "", bearer(token))
	var v struct{ Runs []service.RunnerRunDTO }
	json.Unmarshal([]byte(out), &v)
	if len(v.Runs) != 1 {
		u.Fatalf("запуски программы: %s", out)
	}
	return v.Runs[0].ID
}

// Весь путь человека: включить запуск, подключить программу, назначить, остановить, повторить. LAUNCH_SHOTS=каталог —
// снимки для глаз.
func TestBrowserAgentLaunch(t *testing.T) {
	shots := os.Getenv("LAUNCH_SHOTS")
	uiTest(t, func(u *U) {
		ctx := context.Background()
		if err := u.st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
			u.Fatalf("пароль: %v", err)
		}
		shot := func(name string, w int) {
			if shots != "" {
				u.shot(filepath.Join(shots, name+".png"), w)
			}
		}
		u.project("demo", "Demo")
		u.loginUser("owner", "owner-password-1")
		send := func(method, path, body string) string { return u.send(method, path, body) }
		send("POST", "/api/v1/users", `{"kind":"agent","name":"bot-dev-1","agent_role":"dev"}`)
		send("POST", "/api/v1/users", `{"kind":"agent","name":"bot-qa-1","agent_role":"qa"}`)
		task := u.task("demo", "Add an export button", map[string]any{"status": "in_progress"})
		u.task("demo", "Check the export", map[string]any{"assignee": "bot-qa-1"})

		// Выключено — на карточке ничего не изменилось.
		u.openIssue(task.ID)
		if u.count("[data-runs]") != 0 {
			u.Errorf("панель запуска в проекте, где он выключен")
		}

		u.open("/settings/projects/demo")
		u.click(`[data-launch-on]`)
		u.setValue(`[data-launch-limit]`, "2")
		u.click(`[data-launch-save]`)
		u.waitToast("saved", false)
		shot("settings-empty", 1280)

		// Программ нет: карточка говорит об этом сразу, а не висит молча.
		u.openIssue(task.ID)
		u.wait("нет программы", `document.querySelector("[data-runs]").textContent.includes("no runner yet")`)
		shot("issue-no-runner", 1280)

		u.open("/settings/projects/demo")
		u.clickUntil(`[data-runner-new]`, "диалог программы", `document.querySelector("#dlg-runner-new").open`)
		u.fill(`#dlg-runner-new input[name=name]`, "Work laptop")
		u.click(`#dlg-runner-new button.primary`)
		u.wait("токен показан", `document.querySelector("#dlg-runner-once").open`)
		token := u.jsStr(`document.querySelector("#dlg-runner-once [data-token-once]").textContent`)
		if !strings.HasPrefix(token, "dsr_") {
			u.Fatalf("токен: %q", token)
		}
		u.click(`#dlg-runner-once button.primary`)
		u.wait("программа в списке", `document.querySelector("[data-runners]").textContent.includes("Work laptop")`)
		if u.jsBool(`document.documentElement.innerHTML.includes("` + token + `")`) {
			u.Errorf("токен остался на странице")
		}

		// Запуск выбором агента, программа не на связи.
		u.openIssue(task.ID)
		u.clickUntil(`[data-launch]`, "выбор агента", `document.querySelector("#dlg-launch").open`)
		u.setValue(`#dlg-launch select[name=who]`, "agent:bot-dev-1")
		shot("issue-pick", 1280)
		u.click(`#dlg-launch button.primary`)
		u.wait("ждёт", `!!document.querySelector('[data-runs] .run-st[data-state=queued]')`)
		u.wait("программа не подключена", `document.querySelector("[data-runs]").textContent.includes("No runner is connected")`)
		shot("issue-offline", 1280)

		stream := openStream(t, u.base, token)
		stream.want(t, "hello", "wake")
		run := u.runnerRun(token)
		u.runnerCall(token, "claim", run, `{"claim":"claim-of-browser-test"}`)
		u.runnerCall(token, "heartbeat", run, `{"claim":"claim-of-browser-test","running":true}`)
		u.slowRefresh()
		u.wait("идёт — без перезагрузки", `!!document.querySelector('[data-runs] .run-st[data-state=running]')`)
		shot("issue-running", 1280)
		shot("issue-running-phone", 390)
		u.dark(true)
		shot("issue-running-dark", 1280)
		u.dark(false)
		u.viewport(1280, 900)
		u.open("/?project=demo")
		u.wait("отметка на доске", `!!document.querySelector('.card .run-st[data-state=running]')`)
		shot("board", 1280)
		u.open("/settings/projects/demo")
		u.wait("подключена", `!!document.querySelector("[data-runners] .chip.ok")`)
		shot("settings", 1280)

		u.openIssue(task.ID)
		if who := u.jsStr(`document.querySelector(".yt-fields").textContent`); !strings.Contains(who, "bot-dev-1") {
			u.Errorf("запуск не назначил карточку агенту")
		}
		u.answerDialogs("")
		u.click(`[data-run-stop]`)
		u.wait("останавливается", `!!document.querySelector('[data-runs] .run-st[data-state=stopping]')`)
		u.runnerCall(token, "finish", run, `{"claim":"claim-of-browser-test","outcome":"stopped"}`)
		u.wait("остановлен", `!!document.querySelector('[data-runs] .run-st[data-state=stopped]')`)
		u.click(`[data-run-retry]`)
		u.wait("снова ждёт", `!!document.querySelector('[data-runs] .run-st[data-state=queued]')`)
		run = u.runnerRun(token)
		u.runnerCall(token, "claim", run, `{"claim":"claim-of-browser-test"}`)
		u.runnerCall(token, "finish", run, `{"claim":"claim-of-browser-test","outcome":"failed","reason":"exit code 1"}`)
		u.wait("ошибка с причиной", `!!document.querySelector('[data-runs] .run-st[data-state=failed]') && document.querySelector("[data-runs]").textContent.includes("exit code 1")`)
		// Нет связи: повтор предупреждает, что прежний агент может ещё работать; отказ ничего не запускает.
		if _, err := u.st.DB.Exec(`UPDATE agent_runs SET state = 'lost', note = '', ended_at = NULL WHERE id = ?`, run); err != nil {
			u.Fatalf("%v", err)
		}
		u.openIssue(task.ID)
		u.wait("предупреждение", `document.querySelector("[data-runs]").textContent.includes("may still be working")`)
		shot("issue-lost", 1280)
		for i, button := range []string{`[data-run-retry]`, `[data-launch]`} {
			u.dismissNextDialog()
			u.click(button)
			u.wait("вопрос перед "+button, fmt.Sprintf(`(sessionStorage.getItem("__dlg") || "").split("two agents may work").length > %d`, i+1))
		}
		u.dismissNextDialog()
		u.click(`.yt-fields [data-field="assignee"]`)
		u.click(`.yt-pop .opt[data-value="bot-qa-1"]`)
		u.wait("вопрос перед сменой исполнителя", `(sessionStorage.getItem("__dlg") || "").split("two agents may work").length > 3`)
		var runs int
		if u.st.DB.QueryRow(`SELECT COUNT(*) FROM agent_runs`).Scan(&runs); runs != 2 {
			u.Errorf("после отказа запусков %d", runs)
		}

		// Кто может запускать решает владелец.
		send("POST", "/api/v1/users", `{"username":"mary","password":"password-of-mary","role":"admin"}`)
		u.open("/settings/projects/demo")
		u.click(`[data-launch-person]`)
		u.wait("разрешено", `!!document.querySelector("[data-launch-people] .chip.ok")`)
		shot("settings-people", 1280)

		// Доску вернули из копии: программы нет, и настройки говорят почему.
		if err := service.New(u.st).Runs().MarkRestored(ctx); err != nil {
			u.Fatalf("%v", err)
		}
		if _, err := service.New(u.st).Runs().Settle(ctx); err != nil {
			u.Fatalf("%v", err)
		}
		u.open("/settings/projects/demo")
		u.wait("восстановлена", `document.querySelector("[data-runners]").textContent.includes("restored from a backup")`)
		shot("settings-restored", 1280)
		// Пока у владельца нет пароля, вместо формы — команда для машины доски.
		if _, err := u.st.DB.Exec(`UPDATE users SET pw_hash = '' WHERE kind = 'owner'`); err != nil {
			u.Fatalf("%v", err)
		}
		u.open("/account")
		u.wait("команда", `document.querySelectorAll("#owner-password .ps-cmd").length === 2 && !document.querySelector("[data-account-pw]")`)
		shot("account-first-password", 1280)
		u.lang("ru")
		u.open("/settings/users")
		u.wait("команда у пользователей", `!!document.querySelector("#owner-password")`)
		shot("users-first-password-phone", 390)
		u.openIssue(task.ID)
		shot("issue-failed-ru", 1280)
		u.open("/settings/projects/demo")
		shot("settings-ru", 1280)
	})
}
