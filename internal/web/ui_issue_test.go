//go:build ui

package web

// UI-тесты страницы задачи: панель полей, правка на месте, лента активности. Снимки для глаз —
// TestBrowserIssueShots, только с ISSUE_SHOTS=каталог.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// ytWorkflow — процесс как у доски владельца (docs/status-model.md), с
// английскими подписями из спецификации.
func (u *U) ytWorkflow() int64 {
	st := []workflow.WStatus{
		{Key: "todo", Label: "Backlog", Color: "#868e96", Category: "backlog"},
		{Key: "ready", Label: "To Do", Color: "#5c7080", Category: "active"},
		{Key: "in_progress", Label: "In Progress", Color: "#3b5bdb", Category: "active"},
		{Key: "review", Label: "Code Review", Color: "#1098ad", Category: "active"},
		{Key: "qa", Label: "Testing", Color: "#0ca678", Category: "active"},
		{Key: "blocked", Label: "Blocked", Color: "#c0362c", Category: "waiting"},
		{Key: "done", Label: "Done", Color: "#2b8a3e", Category: "done"},
		{Key: "cancelled", Label: "Won't Do", Color: "#adb5bd", Category: "cancelled"},
	}
	tr := []workflow.Transition{
		{From: "todo", To: "ready"}, {From: "todo", To: "cancelled"},
		{From: "ready", To: "todo"}, {From: "ready", To: "in_progress"}, {From: "ready", To: "qa"}, {From: "ready", To: "blocked"}, {From: "ready", To: "cancelled"},
		{From: "in_progress", To: "review"}, {From: "in_progress", To: "ready"}, {From: "in_progress", To: "qa"}, {From: "in_progress", To: "blocked"}, {From: "in_progress", To: "cancelled"},
		{From: "review", To: "ready"}, {From: "review", To: "qa"}, {From: "review", To: "blocked"},
		{From: "qa", To: "done"}, {From: "qa", To: "ready"}, {From: "qa", To: "blocked"},
		{From: "blocked", To: "todo"}, {From: "blocked", To: "ready"}, {From: "blocked", To: "in_progress"}, {From: "blocked", To: "review"}, {From: "blocked", To: "qa"}, {From: "blocked", To: "cancelled"},
		{From: "done", To: "ready"}, {From: "done", To: "todo"}, {From: "cancelled", To: "todo"},
	}
	return u.workflow("Doska", st, tr)
}

// pngBytes — маленькая картинка для вложений и вставки.
func issuePNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(40 + x*3%200), uint8(90 + y*5%150), 200, 255})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

// uploadAs — вложение по токену от имени агента.
func (u *U) uploadAs(id int64, name string, body []byte, author string) {
	req, _ := http.NewRequestWithContext(u.ctx, "POST", fmt.Sprintf("%s/api/tasks/%d/attachments?author=%s", u.base, id, author), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+u.token)
	req.Header.Set("X-Filename", name)
	req.Header.Set("Content-Type", "image/png")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 201 {
		u.Fatalf("вложение: %v %v", err, resp)
	}
	resp.Body.Close()
}

// ownerAPI — запрос из страницы, сессией владельца (подпись «владелец»).
func (u *U) ownerAPI(method, path string, body map[string]any) {
	body["author"] = store.Owner()
	var res string
	u.js(fmt.Sprintf(`fetch(%s, {method: %s, headers: {"Content-Type": "application/json"}, body: JSON.stringify(%s)})
  .then((r) => r.ok ? "" : r.text())`, jsq(path), jsq(method), mustJSON(body)), &res)
	if res != "" {
		u.Fatalf("%s %s от владельца: %s", method, path, res)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// issueFixture — задача со всем, что показывает страница: эпик, связи,
// подзадачи, вложение, спринты, релиз, метки, время, комментарии.
type issueFixture struct {
	Epic, Task, Dep, Blocks1, Blocks2, Sub1, Sub2 *service.TaskDTO
	Active, Planned, Later                        *store.Sprint
}

func (u *U) seedIssue() *issueFixture {
	f := &issueFixture{}
	u.projectWithWorkflow("doska", "Doska", u.ytWorkflow())
	u.project("infra", "Infrastructure")
	f.Epic = u.task("doska", "English UI and YouTrack-like UX", map[string]any{"type": "epic"})
	f.Dep = u.task("doska", "i18n: English by default, one message catalog", map[string]any{"parent": f.Epic.ID, "estimate": 5})
	f.Task = u.task("doska", "YouTrack-like UX: research and design spec", map[string]any{
		"parent": f.Epic.ID, "estimate": 3, "estimate_hours": 4, "value": 4, "priority": "P1", "assignee": "claude-design",
		"tags": []string{"ux", "i18n"}, "create_labels": true, "start_date": time.Now().Format(store.DateLayout),
		"due":         time.Now().AddDate(0, 0, 4).Format(store.DateLayout),
		"description": "Take JetBrains YouTrack as the reference: board, issue view,\nissue list, command dialog, shortcuts.\n\n**Deliver**\n- docs/youtrack-ux-spec.md: copy / skip / why, mapped onto JQL search, hotkeys and MCP\n- mockups in web/mockups/ (EN, light and dark)\n- implementation slices of ≤3 SP",
		"refs":        "branch `design/youtrack`, commit 40b65dc",
	})
	f.Blocks1 = u.task("doska", "Issue view: fields panel on the right", map[string]any{"estimate": 3})
	f.Blocks2 = u.task("doska", "Command API: parse «state … for me …», dry run", map[string]any{"estimate": 3})
	f.Sub1 = u.task("doska", "Collect YouTrack help pages", map[string]any{"type": "subtask", "parent": f.Task.ID, "estimate": 1})
	f.Sub2 = u.task("doska", "Draw the issue view mockup", map[string]any{"type": "subtask", "parent": f.Task.ID, "estimate": 2})
	u.api("POST", fmt.Sprintf("/api/tasks/%d/links", f.Task.ID), map[string]any{"type": "blocked_by", "to": f.Dep.ID}, nil)
	u.api("POST", fmt.Sprintf("/api/tasks/%d/links", f.Task.ID), map[string]any{"type": "blocks", "to": f.Blocks1.ID}, nil)
	u.api("POST", fmt.Sprintf("/api/tasks/%d/links", f.Task.ID), map[string]any{"type": "blocks", "to": f.Blocks2.ID}, nil)
	today := time.Now()
	f.Active = u.sprint("doska", "Sprint 4", map[string]any{"start_date": today.AddDate(0, 0, -6).Format(store.DateLayout), "end_date": today.AddDate(0, 0, 8).Format(store.DateLayout), "capacity": 20})
	u.startSprint(f.Active.ID)
	f.Later = u.sprint("doska", "Sprint 6", map[string]any{"start_date": today.AddDate(0, 0, 23).Format(store.DateLayout), "end_date": today.AddDate(0, 0, 36).Format(store.DateLayout)})
	f.Planned = u.sprint("doska", "Sprint 5", map[string]any{"start_date": today.AddDate(0, 0, 9).Format(store.DateLayout), "end_date": today.AddDate(0, 0, 22).Format(store.DateLayout), "capacity": 18})
	u.api("POST", "/api/projects/doska/versions", map[string]any{"name": "0.4"}, nil)
	u.patch(f.Task.ID, map[string]any{"sprint": f.Active.ID, "fix_version": "0.4", "author": "claude-design"})
	for _, st := range []string{"ready", "in_progress"} {
		u.patch(f.Task.ID, map[string]any{"status": st, "author": "claude-design"})
	}
	for _, st := range []string{"ready", "in_progress", "review", "qa", "done"} {
		u.patch(f.Sub1.ID, map[string]any{"status": st})
	}
	u.api("POST", fmt.Sprintf("/api/tasks/%d/comments", f.Task.ID), map[string]any{"author": "claude-design",
		"text": "Research done: public help pages for the board, commands, shortcuts, activity stream and saved searches. Mockups are in `web/mockups/`.\n\nStatus names follow the owner's list: **To Do** is the old `ready`, **Backlog** is `todo` and is not a board column."}, nil)
	u.api("POST", fmt.Sprintf("/api/tasks/%d/worklog", f.Task.ID), map[string]any{"author": "claude-design", "time": "2h 10m", "comment": "research and mockups"}, nil)
	u.uploadAs(f.Task.ID, "board-1440-dark.png", issuePNG(120, 80), "claude-design")
	return f
}

// arrow — клавиша без текста (стрелки, Home, End): rawKeyDown и keyUp.
func (u *U) arrow(name string) {
	vk := map[string]int{"ArrowDown": 40, "ArrowUp": 38, "Home": 36, "End": 35}[name]
	for _, typ := range []string{"rawKeyDown", "keyUp"} {
		if err := u.p.call(u.ctx, "Input.dispatchKeyEvent", map[string]any{"type": typ, "key": name, "code": name, "windowsVirtualKeyCode": vk}, nil); err != nil {
			u.Fatalf("клавиша %s: %v", name, err)
		}
	}
}

func (u *U) dark(on bool) {
	v := "light"
	if on {
		v = "dark"
	}
	if err := u.p.call(u.ctx, "Emulation.setEmulatedMedia", map[string]any{
		"features": []map[string]any{{"name": "prefers-color-scheme", "value": v}}}, nil); err != nil {
		u.Fatalf("тема: %v", err)
	}
}

// shot — снимок всей страницы шириной w в файл.
func (u *U) shot(file string, w int) {
	u.viewport(w, 900)
	h := u.jsInt(`Math.max(document.documentElement.scrollHeight, document.body.scrollHeight)`)
	if h < 600 {
		h = 600
	}
	u.viewport(w, h)
	time.Sleep(150 * time.Millisecond)
	var out struct {
		Data string `json:"data"`
	}
	if err := u.p.call(u.ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &out); err != nil {
		u.Fatalf("снимок: %v", err)
	}
	b, _ := base64.StdEncoding.DecodeString(out.Data)
	if err := os.WriteFile(file, b, 0o644); err != nil {
		u.Fatalf("снимок: %v", err)
	}
	u.viewport(w, 900)
}

// TestBrowserIssueShots — снимки страницы задачи для глаз: 1440 и 390, светлая и
// тёмная тема, и выбор статуса открытым. Только с ISSUE_SHOTS=каталог.
func TestBrowserIssueShots(t *testing.T) {
	dir := os.Getenv("ISSUE_SHOTS")
	if dir == "" {
		t.Skip("ISSUE_SHOTS не задан")
	}
	os.MkdirAll(dir, 0o755)
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		u.ownerAPI("POST", fmt.Sprintf("/api/tasks/%d/comments", f.Task.ID), map[string]any{"text": "Statuses are already renamed. Keep JQL as the query language, just give it completion."})
		path := fmt.Sprintf("/browse/%d", f.Task.ID)
		// Снимки для сверки с макетом: 1440 в тёмной теме и телефон 390.
		for _, v := range []struct {
			w    int
			dark bool
			name string
		}{{1440, true, "issue-1440-dark.png"}, {390, false, "issue-390.png"}} {
			u.dark(v.dark)
			u.viewport(v.w, 900)
			u.open(path)
			u.wait("панель полей", `document.querySelector(".yt-fields .fr[data-field=status]")`)
			u.shot(filepath.Join(dir, v.name), v.w)
		}
		u.viewport(1440, 900)
		u.dark(false)
	})
}

// fields_state_allowed_only: выбор статуса предлагает только разрешённые
// процессом переходы, выбранный уходит PATCH и показывается в панели.
func TestBrowserIssueFieldsStateAllowedOnly(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		u.open(fmt.Sprintf("/browse/%d", f.Task.ID))
		u.clickUntil(`.yt-fields .fr[data-field=status]`, "выбор статуса", `document.querySelector(".yt-fields .fr[data-field=status] .yt-pop")`)
		var got []string
		u.js(`[...document.querySelectorAll(".yt-fields .fr[data-field=status] .yt-pop .opt")].map((o) => o.dataset.value)`, &got)
		want := "ready,review,qa,blocked,cancelled" // порядок процесса, без текущего и без запрещённых
		if strings.Join(got, ",") != want {
			u.Fatalf("переходы из In Progress: %v, ждали %s", got, want)
		}
		u.arrow("ArrowDown") // курсор на первом — To Do; вниз — Code Review
		u.key("Enter")
		u.waitToast("State: Code Review", false)
		u.wait("статус в панели", `document.querySelector(".yt-fields .fr[data-field=status] .pill").textContent.trim() === "Code Review"`)
		if s := u.get(f.Task.ID).Status; s != "review" {
			u.Fatalf("статус на сервере: %s", s)
		}
		// Фокус вернулся на строку поля: с клавиатуры можно продолжать.
		u.wait("фокус на строке статуса", `document.activeElement && document.activeElement.matches(".fr[data-field=status]")`)
		// В «ожидание» — с вопросом «почему», ответ ложится комментарием.
		u.answerDialogs("waits for the i18n catalog")
		u.key("Enter")
		u.wait("выбор открыт", `document.querySelector(".fr[data-field=status] .yt-pop")`)
		u.js(`document.querySelector('.fr[data-field=status] .yt-pop .opt[data-value=blocked]').click()`, nil)
		u.waitToast("State: Blocked", false)
		if !strings.Contains(strings.Join(u.comments(f.Task.ID), "|"), "waits for the i18n catalog") {
			u.Fatalf("причина не легла комментарием: %v", u.comments(f.Task.ID))
		}
	})
}

// fields_conflict_409: правка поля, пока задачу поменял агент, — отказ 409 с
// сообщением, ничего не записано, страница перечитана и показывает правду.
func TestBrowserIssueFieldsConflict409(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		u.open(fmt.Sprintf("/browse/%d", f.Task.ID))
		u.patch(f.Task.ID, map[string]any{"priority": "P3", "author": "claude-a"}) // агент успел раньше
		u.clickUntil(`.yt-fields .fr[data-field=priority]`, "выбор приоритета", `document.querySelector(".fr[data-field=priority] .yt-pop")`)
		u.click(`.fr[data-field=priority] .yt-pop .opt[data-value=P0]`)
		u.waitToast("Not saved", true)
		if p := u.get(f.Task.ID).PriorityLabel; p != "P3" {
			u.Fatalf("приоритет записан мимо 409: %s", p)
		}
		u.wait("страница перечитана: видно P3 агента", `document.querySelector(".fr[data-field=priority] .prio").textContent.trim() === "P3"`)
	})
}

// Спринт: поиск по имени, идущий первым, затем запланированные по дате;
// закрытых нет; выбор уходит PATCH sprint.
func TestBrowserIssueFieldsSprintPicker(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.sprint("doska", "Sprint 3", nil) // без дат — после датированных
		u.login()
		u.open(fmt.Sprintf("/browse/%d", f.Blocks1.ID))
		u.click(`.yt-fields .fr[data-field=sprint]`)
		u.wait("выбор спринта", `document.querySelector(".fr[data-field=sprint] .yt-pop .q")`)
		var names []string
		u.js(`[...document.querySelectorAll(".fr[data-field=sprint] .yt-pop .opt")].map((o) => o.dataset.label)`, &names)
		if strings.Join(names, ",") != "Sprint 4,Sprint 5,Sprint 6,Sprint 3,Next sprint" {
			u.Fatalf("порядок спринтов: %v", names)
		}
		u.fill(`.fr[data-field=sprint] .yt-pop .q`, "Sprint 5")
		u.wait("фильтр", `[...document.querySelectorAll(".fr[data-field=sprint] .yt-pop .opt")].filter((o) => !o.hidden).length === 1`)
		u.key("Enter")
		u.waitToast("Moved to Sprint 5", false)
		if sp := u.get(f.Blocks1.ID).SprintName; sp != "Sprint 5" {
			u.Fatalf("спринт на сервере: %q", sp)
		}
	})
}

// Остальные поля: исполнитель новым именем, метки (+ новая), оценка в часах,
// срок; Esc отменяет и не пишет ничего.
func TestBrowserIssueFieldsEditInPlace(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		u.open(fmt.Sprintf("/browse/%d", f.Blocks1.ID))

		u.click(`.fr[data-field=assignee]`)
		u.fill(`.fr[data-field=assignee] .yt-pop .q`, "claude-review")
		u.wait("пункт нового имени", `document.querySelector(".fr[data-field=assignee] .yt-pop .opt.free")`)
		u.key("Enter")
		u.waitToast("Assignee: claude-review", false)

		u.clickUntil(`.fr[data-field=tags]`, "метки", `document.querySelector(".fr[data-field=tags] .yt-pop .opt[data-value=ux]")`)
		u.click(`.fr[data-field=tags] .yt-pop .opt[data-value=ux]`)
		u.fill(`.fr[data-field=tags] .yt-pop .q`, "board")
		u.key("Enter")         // «+ create label «board»»
		u.click(`.yt-created`) // щелчок мимо применяет
		u.waitToast("Labels: ", false)
		if tags := strings.Join(u.get(f.Blocks1.ID).Tags, ","); tags != "board,ux" && tags != "ux,board" {
			u.Fatalf("метки: %s", tags)
		}

		u.click(`.fr[data-field=estimate_hours]`)
		u.fill(`.fr[data-field=estimate_hours] .yt-pop input`, "6")
		u.key("Enter")
		u.waitToast("Original estimate: 6", false)
		if h := u.get(f.Blocks1.ID).Hours; h == nil || *h != 6 {
			u.Fatalf("оценка в часах: %v", h)
		}

		before := u.get(f.Blocks1.ID).UpdatedAt
		u.click(`.fr[data-field=due]`)
		u.setValue(`.fr[data-field=due] .yt-pop input`, "2030-01-02")
		u.key("Escape")
		u.wait("выбор закрыт", `!document.querySelector(".yt-pop")`)
		if after := u.get(f.Blocks1.ID).UpdatedAt; after != before {
			u.Fatalf("Esc записал срок")
		}
		u.click(`.fr[data-field=due]`)
		u.setValue(`.fr[data-field=due] .yt-pop input`, "2030-01-02")
		u.click(`.fr[data-field=due] .yt-pop button.primary`)
		u.waitToast("Due date: 2030-01-02", false)
		if d := u.get(f.Blocks1.ID).Due; d != "2030-01-02" {
			u.Fatalf("срок: %s", d)
		}
	})
}

// Открытый выбор поля переживает автообновление: страница не перечитывается
// под ним, а после закрытия обновляется снова.
func TestBrowserIssuePopupSurvivesAutoRefresh(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		u.open(fmt.Sprintf("/browse/%d", f.Task.ID))
		u.click(`.fr[data-field=assignee]`)
		u.fill(`.fr[data-field=assignee] .yt-pop .q`, "half-typed")
		u.refreshMark()
		u.patch(f.Task.ID, map[string]any{"priority": "P0", "author": "claude-a"})
		u.never("перечитывание под открытым выбором", `!document.querySelector("#main [data-qa-stale]")`, refreshWait())
		if v := u.jsStr(`document.querySelector(".fr[data-field=assignee] .yt-pop .q").value`); v != "half-typed" {
			u.Fatalf("набранное пропало: %q", v)
		}
		u.key("Escape")
		u.waitRefreshed("после закрытия выбора")
		u.wait("свежий приоритет", `document.querySelector(".fr[data-field=priority] .prio").textContent.trim() === "P0"`)
	})
}

// ctrlEnter — Ctrl+Enter в поле с фокусом.
func (u *U) ctrlEnter() {
	u.actAt = time.Now().UnixMilli()
	for _, typ := range []string{"rawKeyDown", "keyUp"} {
		if err := u.p.call(u.ctx, "Input.dispatchKeyEvent", map[string]any{"type": typ, "key": "Enter", "code": "Enter",
			"windowsVirtualKeyCode": 13, "modifiers": 2}, nil); err != nil {
			u.Fatalf("Ctrl+Enter: %v", err)
		}
	}
}

// typeText — набор в поле с фокусом (настоящие события ввода).
func (u *U) typeText(s string) {
	if err := u.p.call(u.ctx, "Input.insertText", map[string]any{"text": s}, nil); err != nil {
		u.Fatalf("ввод: %v", err)
	}
}

// inline_edit_summary_desc: e — заголовок на месте, Tab — в описание,
// Ctrl+Enter сохраняет, Esc отменяет; своя правка поля в панели не ломает
// открытую правку; 409 оставляет набранное, повторное Save перезаписывает.
func TestBrowserIssueInlineEditSummaryDesc(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		u.open(fmt.Sprintf("/browse/%d", f.Task.ID))

		u.key("e")
		u.wait("заголовок в правке", `document.activeElement && document.activeElement.matches("h1 [data-inline-input=title]")`)
		u.typeText("Issue view: research and spec")
		u.key("Tab")
		u.wait("описание в правке", `document.activeElement && document.activeElement.matches("textarea[data-inline-input=description]")`)
		u.js(`(() => { const t = document.activeElement; t.setSelectionRange(t.value.length, t.value.length); })()`, nil)
		u.typeText("\n\nUpdated in place.")
		// Своя правка поля, пока обе правки открыты: страница перечитывается, правки — на месте.
		u.js(`document.querySelector('.fr[data-field=priority]').click()`, nil)
		u.wait("выбор приоритета", `document.querySelector(".fr[data-field=priority] .yt-pop")`)
		u.click(`.fr[data-field=priority] .yt-pop .opt[data-value=P2]`)
		u.waitToast("Priority: P2", false)
		u.wait("правки пережили перечитывание",
			`document.querySelector("[data-inline-input=title]") && document.querySelector("[data-inline-input=description]").value.endsWith("Updated in place.")`)
		u.click(`textarea[data-inline-input=description]`)
		u.ctrlEnter()
		u.waitToast("Description saved", false)
		if d := u.get(f.Task.ID).Description; !strings.HasSuffix(d, "Updated in place.") {
			u.Fatalf("описание на сервере: %q", d)
		}
		u.wait("заголовок всё ещё в правке", `document.querySelector("[data-inline-input=title]")`)
		u.click(`[data-inline-input=title]`)
		u.key("Enter")
		u.waitToast("Summary saved", false)
		if ti := u.get(f.Task.ID).Title; ti != "Issue view: research and spec" {
			u.Fatalf("заголовок на сервере: %q", ti)
		}
		u.wait("заголовок отрисован", `document.querySelector("h1.yt-summary").textContent.trim() === "Issue view: research and spec"`)

		// Esc — отмена без записи.
		before := u.get(f.Task.ID).UpdatedAt
		u.clickUntil(`.yt-desc`, "описание в правке", `document.querySelector("textarea[data-inline-input=description]")`)
		u.typeText("throw away")
		u.key("Escape")
		u.wait("правка закрыта", `!document.querySelector("[data-editing]")`)
		if u.get(f.Task.ID).UpdatedAt != before {
			u.Fatalf("Esc записал описание")
		}

		// 409: агент поменял описание, пока владелец набирал.
		u.clickUntil(`.yt-desc`, "описание в правке", `document.querySelector("textarea[data-inline-input=description]")`)
		u.js(`(() => { const t = document.querySelector("textarea[data-inline-input=description]"); t.focus(); t.select(); })()`, nil)
		u.typeText("Owner's version")
		u.patch(f.Task.ID, map[string]any{"description": "Agent's version", "author": "claude-a"})
		u.ctrlEnter()
		u.waitToast("Not saved", true)
		u.wait("текст на месте и предупреждение", `document.querySelector("textarea[data-inline-input=description]").value === "Owner's version" && document.querySelector(".yt-editing .conflict")`)
		if d := u.get(f.Task.ID).Description; d != "Agent's version" {
			u.Fatalf("409 записал: %q", d)
		}
		u.click(`[data-inline-save=description]`)
		u.waitToast("Description saved", false)
		if d := u.get(f.Task.ID).Description; d != "Owner's version" {
			u.Fatalf("повторное Save: %q", d)
		}
	})
}

// Правка на месте переживает автообновление: пока она открыта, страница не
// перечитывается, а перечитывание по кнопке «Refresh» возвращает набранное.
func TestBrowserIssueInlineEditSurvivesRefresh(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		u.open(fmt.Sprintf("/browse/%d", f.Task.ID))
		u.clickUntil(`.yt-desc`, "описание в правке", `document.querySelector("textarea[data-inline-input=description]")`)
		u.typeText("half-typed ")
		u.refreshMark()
		u.patch(f.Task.ID, map[string]any{"priority": "P0", "author": "claude-a"})
		u.wait("пометка «не обновляется»", `document.getElementById("stale") && !document.getElementById("stale").hidden`)
		if u.jsBool(`!document.querySelector("#main [data-qa-stale]")`) {
			u.Fatalf("страница перечитана под открытой правкой")
		}
		u.click(`#stale`)
		u.wait("свежий приоритет", `document.querySelector(".fr[data-field=priority] .prio").textContent.trim() === "P0"`)
		if v := u.jsStr(`document.querySelector("textarea[data-inline-input=description]").value`); !strings.Contains(v, "half-typed ") {
			u.Fatalf("набранное пропало: %q", v)
		}
	})
}

// вкладки ленты и порядок — на браузер: переживают перезагрузку и
// автообновление; «Newest first» ставит поле комментария наверх; Reply цитирует
// автора, Ctrl+Enter отправляет.
func TestBrowserIssueActivityFilters(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		u.open(fmt.Sprintf("/browse/%d", f.Task.ID))
		visible := `[...document.querySelectorAll("[data-activity] .entries > li")].filter((l) => l.offsetParent !== null).map((l) => l.dataset.act)`
		kinds := func() []string {
			var out []string
			u.js(visible, &out)
			return out
		}
		all := kinds()
		has := map[string]bool{}
		for _, k := range all {
			has[k] = true
		}
		if !has["comment"] || !has["history"] || !has["time"] {
			u.Fatalf("All: %v", all)
		}
		if u.count(`[data-activity] .yt-changes .f`) == 0 || !u.jsBool(`[...document.querySelectorAll("[data-activity] .entry-head span")].some((s) => / changes$/.test(s.textContent))`) {
			u.Errorf("история без полей или без «N changes»")
		}

		u.click(`[data-act-tab=comments]`)
		for _, k := range kinds() {
			if k != "comment" {
				u.Fatalf("Comments показывает %v", kinds())
			}
		}
		u.click(`[data-act-order]`)
		u.wait("свежие сверху", `document.querySelector("[data-activity]").dataset.order === "newest"`)
		above := `document.querySelector(".yt-compose").getBoundingClientRect().top < document.querySelector("[data-activity] .entries").getBoundingClientRect().top`
		if !u.jsBool(above) {
			u.Errorf("Newest first: поле комментария не наверху")
		}

		// Перезагрузка: выбор помнит браузер.
		u.open(fmt.Sprintf("/browse/%d", f.Task.ID))
		if !u.jsBool(`document.querySelector("[data-act-tab=comments]").getAttribute("aria-selected") === "true" && document.querySelector("[data-activity]").dataset.order === "newest"`) {
			u.Fatalf("выбор не пережил перезагрузку")
		}
		// Автообновление (подмена #main) — тоже.
		u.patch(f.Task.ID, map[string]any{"priority": "P0", "author": "claude-a"})
		u.js(`window.TB.refresh()`, nil)
		u.wait("свежий приоритет", `document.querySelector(".fr[data-field=priority] .prio").textContent.trim() === "P0"`)
		if !u.jsBool(`document.querySelector("[data-activity]").dataset.show === "comments" && document.querySelector("[data-activity]").dataset.order === "newest"`) {
			u.Fatalf("выбор не пережил перечитывание")
		}

		// Time: только списанное.
		u.click(`[data-act-tab=time]`)
		if k := kinds(); len(k) != 1 || k[0] != "time" {
			u.Errorf("Time: %v", k)
		}
		// Стрелкой влево — History.
		u.arrow("ArrowLeft")
		u.wait("History стрелкой", `document.querySelector("[data-activity]").dataset.show === "history"`)

		// Reply цитирует и упоминает; Ctrl+Enter отправляет.
		u.click(`[data-act-tab=all]`)
		u.click(`button[data-reply]`)
		u.wait("цитата в поле", `(() => { const t = document.querySelector("form[data-form=comment] textarea"); return document.activeElement === t && t.value.startsWith("> Research done") && t.value.endsWith("@claude-design "); })()`)
		u.typeText("agreed")
		u.ctrlEnter()
		u.waitToast("Comment added", false)
		if c := u.comments(f.Task.ID); len(c) == 0 || !strings.HasSuffix(c[len(c)-1], "@claude-design agreed") {
			u.Errorf("ответ: %q", c)
		}
	})
}

// Ревью r4, S6: «убрать из спринта» на странице задачи решает процесс, а не флаг
// очереди: в процессе без флага To Do всё равно снимается, начатая — нет.
func TestBrowserSprintLeaveFollowsWorkflowR4S6(t *testing.T) {
	uiTest(t, func(u *U) {
		f := store.DoskaFlow()
		f.Statuses[1].Queue = false // To Do без флага очереди
		wf := u.workflow(f.Name, f.Statuses, f.Transitions)
		u.projectWithWorkflow("alpha", "Alpha", wf)
		cur := u.sprint("alpha", "Sprint 1", nil)
		u.startSprint(cur.ID)
		ready := u.task("alpha", "Todo", map[string]any{"status": "ready"})
		u.patch(ready.ID, map[string]any{"sprint": id(cur.ID)})
		wip := u.task("alpha", "Wip", map[string]any{"status": "ready"})
		u.patch(wip.ID, map[string]any{"status": "in_progress", "sprint": id(cur.ID)})
		u.login()
		row := ".fr[data-field=sprint]"
		open := func(tk *service.TaskDTO) {
			u.open("/t/" + id(tk.ID))
			u.click(row)
			u.wait("выбор спринта", `document.querySelector(`+jsq(row+" .yt-pop .opt")+`)`)
		}
		open(ready)
		if u.count(row+` .yt-pop .opt[data-value=""]`) != 1 || u.count(row+" .yt-pop .note[data-blocked]") != 0 {
			u.Errorf("To Do без флага очереди должна сниматься со спринта")
		}
		u.key("Escape")
		open(wip)
		if u.count(row+` .yt-pop .opt[data-value=""]`) != 0 || u.count(row+" .yt-pop .note[data-blocked]") != 1 {
			u.Errorf("начатая не должна сниматься со спринта")
		}
	})
}

// Ревью r4, S5: Undo после ухода из спринта из Blocked — обратный переход
// Backlog → Blocked матрица не знает, но спринт возвращается.
func TestBrowserSprintUndoFromBlockedR4S5(t *testing.T) {
	uiTest(t, func(u *U) {
		f := store.DoskaFlow()
		wf := u.workflow(f.Name, f.Statuses, f.Transitions)
		u.projectWithWorkflow("alpha", "Alpha", wf)
		cur := u.sprint("alpha", "Sprint 1", nil)
		u.startSprint(cur.ID)
		tk := u.task("alpha", "Stuck", map[string]any{"status": "ready"})
		u.patch(tk.ID, map[string]any{"sprint": id(cur.ID), "status": "blocked"})
		u.login()
		u.open("/t/" + id(tk.ID))
		// Крестика «убрать» в разметке больше нет, обработчик остался (backlog, доска): зовём его.
		u.js(`(() => { const b = document.createElement("button"); b.dataset.sprintRemove = "1"; b.textContent = "x";
  document.querySelector(".sprint-pick").append(b); b.click(); })()`, nil)
		u.waitToast("back in Backlog", false)
		if got := u.get(tk.ID); got.SprintID != nil || got.Status != "backlog" {
			u.Fatalf("после снятия: %v %s", got.SprintID, got.Status)
		}
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.click("#toast .toast-undo")
		u.waitToast("Undone", false)
		if got := u.get(tk.ID); got.SprintID == nil || *got.SprintID != cur.ID {
			u.Errorf("Undo не вернул спринт: %v %s", got.SprintID, got.Status)
		}
	})
}

// Ревью r4, S7: своя загрузка картинки и свой комментарий не дают ложного 409
// при сохранении описания, открытого до них.
func TestBrowserIssueOwnWritesNoFalse409R4S7(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		u.open(fmt.Sprintf("/t/%d", f.Task.ID))
		u.clickUntil(`.yt-desc`, "описание в правке", `document.querySelector("textarea[data-inline-input=description]")`)
		u.typeText(" plus text")
		u.js(`(() => { window.__up = false;
  const b = Uint8Array.from(atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="), (c) => c.charCodeAt(0));
  TBIssue.upload(new File([b], "p.png", { type: "image/png" }), "p.png").then(() => { window.__up = true; }); })()`, nil)
		u.wait("картинка загружена", `window.__up === true`)
		u.fill("form[data-form=comment] textarea", "own comment")
		u.click("form[data-form=comment] button")
		u.waitToast("Comment added", false)
		u.wait("правка пережила перечитывание", `document.querySelector("textarea[data-inline-input=description]").value.endsWith("plus text")`)
		u.click(`textarea[data-inline-input=description]`)
		u.ctrlEnter()
		u.waitToast("Description saved", false)
		if d := u.get(f.Task.ID).Description; !strings.HasSuffix(d, "plus text") {
			u.Fatalf("описание на сервере: %q", d)
		}
	})
}
