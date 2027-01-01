//go:build ui

package web

// Wait for DOM state, not time: sleep only while polling a condition.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

var (
	uiBrowser    *browser
	uiBrowserErr error
	uiOnce       sync.Once
)

func TestMain(m *testing.M) {
	code := store.PgTestMain(m)
	if uiBrowser != nil {
		uiBrowser.close()
	}
	os.Exit(code)
}

func sharedBrowser(t *testing.T) *browser {
	t.Helper()
	uiOnce.Do(func() { uiBrowser, uiBrowserErr = launchBrowser() })
	if errors.Is(uiBrowserErr, errNoChrome) {
		if os.Getenv("UI_REQUIRE_CHROME") != "" {
			t.Fatalf("UI-тесты: %v (UI_REQUIRE_CHROME задан; путь — в CHROME)", uiBrowserErr)
		}
		t.Skipf("UI-тесты пропущены: %v; задайте CHROME=путь к браузеру", uiBrowserErr)
	}
	if uiBrowserErr != nil {
		t.Fatalf("Chrome не запустился: %v", uiBrowserErr)
	}
	return uiBrowser
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil && v >= 0 {
		return v
	}
	return def
}

// the real one
func refreshMS() int { return envInt("UI_REFRESH_MS", 1000) }

// Two ticks and a margin.
func refreshWait() time.Duration {
	tick := refreshMS()
	if tick == 0 {
		tick = 15000
	}
	return time.Duration(2*tick)*time.Millisecond + 5*time.Second
}

func waitTimeout() time.Duration { return time.Duration(envInt("UI_TIMEOUT", 10)) * time.Second }

// Answers data-ask dialogs: confirms, and takes prompt text from u.answerDialogs. The log lives in
// sessionStorage to survive navigation. __dlgManual=1 means do not answer.
const dialogScript = `(() => {
  const S = sessionStorage;
  const answer = (d) => {
    if (!d.open || S.getItem("__dlgManual") === "1") return;
    const kind = d.dataset.askKind || "confirm";
    const log = JSON.parse(S.getItem("__dlg") || "[]");
    log.push(kind + ": " + d.querySelector("[data-ask-text]").textContent);
    S.setItem("__dlg", JSON.stringify(log));
    if (S.getItem("__dlgDismiss") === "1") { S.removeItem("__dlgDismiss"); d.close("cancel"); return; }
    if (kind === "prompt") d.querySelector("input").value = S.getItem("__dlgText") || "";
    d.close("ok");
  };
  document.addEventListener("DOMContentLoaded", () => {
    const d = document.querySelector("[data-ask]");
    if (d) new MutationObserver(() => answer(d)).observe(d, { attributes: true, attributeFilter: ["open"] });
  });
})();`

// say() removes a toast after 2.5 s, which polling misses, so every show is recorded.
const toastScript = `(() => {
  window.__toasts = []; window.__toastDoc = Math.random().toString(36).slice(2);
  document.addEventListener("DOMContentLoaded", () => {
    const t = document.getElementById("toast");
    if (t) new MutationObserver(() => {
      if (t.classList.contains("show")) window.__toasts.push({bad: t.classList.contains("bad"), text: t.textContent, at: Date.now()});
    }).observe(t, {attributes: true, childList: true, characterData: true, subtree: true});
  });
})();`

type toastRec struct {
	Bad  bool   `json:"bad"`
	Text string `json:"text"`
	At   int64  `json:"at"`
}

func (u *U) toastLog() (string, []toastRec, error) {
	var r struct {
		Doc  string     `json:"doc"`
		Recs []toastRec `json:"recs"`
	}
	err := u.evalErr(`({doc: window.__toastDoc || "", recs: window.__toasts || []})`, &r)
	return r.Doc, r.Recs, err
}

// app.js ticks every 15 s; in tests everything from 10 s up ticks faster.
func refreshScript() string {
	ms := refreshMS()
	if ms == 0 {
		return ""
	}
	return fmt.Sprintf(`(() => { const si = window.setInterval.bind(window);
  const own = Number(sessionStorage.getItem("__qaRefresh")) || %d;
  window.setInterval = (f, d, ...a) => si(f, d >= 10000 ? own : d, ...a); })();`, ms)
}

func (u *U) refreshEvery(ms int) {
	u.js(fmt.Sprintf(`sessionStorage.setItem("__qaRefresh", "%d")`, ms), nil)
}

// The real 15 s: TestBrowserEditTaskAllFieldsFastRefresh covers the race of a tick with saves.
func (u *U) slowRefresh() { u.refreshEvery(15000) }

// A failing test is skipped with its card key; a passing one fails and asks to remove the line.
var knownBugs = map[string]string{}

// Fatalf and Errorf collect messages, and uiTest decides whether it is a failure or an expected one.
type U struct {
	t     *testing.T
	ctx   context.Context
	srv   *httptest.Server
	base  string
	token string
	st    *store.Store
	p     *page

	toastDoc string // the document toastIdx is valid for
	toastIdx int    // entries below this index are used up by waits
	actAt    int64  // Unix ms of the last click: never looks for no earlier toasts

	mu     sync.Mutex
	failed bool
	msgs   []string
}

const qaAuthor = "qa-bot"

func uiTest(t *testing.T, body func(u *U)) {
	t.Helper()
	b := sharedBrowser(t)
	u := newU(t, b)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				u.record(fmt.Sprintf("panic: %v\n%s", r, debug.Stack()))
			}
		}()
		body(u)
		u.checkPage()
	}()
	<-done
	if u.failed {
		u.artifacts()
	}
	msg := strings.Join(u.msgs, "\n")
	known := knownBugs[t.Name()]
	switch {
	case u.failed && known != "":
		t.Skipf("ОЖИДАЕМЫЙ ОТКАЗ — %s:\n%s", known, msg)
	case u.failed:
		t.Fatal(msg)
	case known != "":
		t.Fatalf("тест прошёл, а числится в knownBugs (%s): похоже, исправлено — уберите %s из knownBugs в ui_harness_test.go", known, t.Name())
	}
}

func newU(t *testing.T, b *browser) *U {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if st.Files, err = store.NewFiles(filepath.Join(dir, "attachments"), 10<<20, 24*time.Hour); err != nil {
		st.Close()
		t.Fatal(err)
	}
	if err := st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
		st.Close()
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	tok := make([]byte, 24)
	rand.Read(tok)
	token := hex.EncodeToString(tok)
	host := ln.Addr().String()
	svc := service.New(st)
	svc.SecondStep().UseSecretKey(testSecretKey)
	svc.SecondStep().Allow(true)
	h, err := newEnrollingHandlerWith(st, svc, Config{Token: token, AllowedHosts: []string{host}})
	if err != nil {
		ln.Close()
		st.Close()
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(func() { srv.Close(); st.Close() })

	p, err := b.newPage(ctx, refreshScript()+dialogScript+toastScript)
	if err != nil {
		t.Fatalf("вкладка Chrome: %v", err)
	}
	t.Cleanup(p.close)
	u := &U{t: t, ctx: ctx, srv: srv, base: "http://" + host, token: token, st: st, p: p}
	return u
}

func (u *U) record(msg string) {
	u.mu.Lock()
	u.failed = true
	u.msgs = append(u.msgs, msg)
	u.mu.Unlock()
}

func caller() string {
	for i := 2; i < 12; i++ {
		_, file, line, ok := runtime.Caller(i)
		if !ok {
			break
		}
		if b := filepath.Base(file); b != "ui_harness_test.go" {
			return fmt.Sprintf("%s:%d", b, line)
		}
	}
	return "?"
}

func (u *U) Fatalf(format string, args ...any) {
	u.record(caller() + ": " + fmt.Sprintf(format, args...))
	runtime.Goexit()
}

func (u *U) Errorf(format string, args ...any) {
	u.record(caller() + ": " + fmt.Sprintf(format, args...))
}

func (u *U) Logf(format string, args ...any) { u.t.Logf(format, args...) }

func (u *U) checkPage() {
	u.p.mu.Lock()
	exc := append([]string(nil), u.p.exceptions...)
	u.p.mu.Unlock()
	if len(exc) > 0 {
		u.record("исключения JS на странице:\n  " + strings.Join(exc, "\n  "))
	}
}

func (u *U) artifacts() {
	dir := os.Getenv("UI_ARTIFACTS")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "doska-ui-artifacts")
	}
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	name := regexp.MustCompile(`[^A-Za-z0-9_-]+`).ReplaceAllString(u.t.Name(), "_")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var shot struct {
		Data string `json:"data"`
	}
	if u.p.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &shot) == nil {
		if b, err := base64.StdEncoding.DecodeString(shot.Data); err == nil {
			os.WriteFile(filepath.Join(dir, name+".png"), b, 0o644)
		}
	}
	if r, err := u.p.eval(ctx, "location.href + '\\n' + document.documentElement.outerHTML", true); err == nil {
		var s string
		json.Unmarshal(r.Result.Value, &s)
		os.WriteFile(filepath.Join(dir, name+".html"), []byte(s), 0o644)
	}
	u.p.mu.Lock()
	extra := fmt.Sprintf("диалоги: %q\nconsole: %q", u.p.dialogs, u.p.console)
	u.p.mu.Unlock()
	u.mu.Lock()
	u.msgs = append(u.msgs, fmt.Sprintf("снимок и HTML: %s.{png,html}\n%s", filepath.Join(dir, name), extra))
	u.mu.Unlock()
}

// The default author is qa-bot.
func (u *U) apiStatus(method, path string, body any) (int, []byte) {
	var rd io.Reader
	if m, ok := body.(map[string]any); ok && method != http.MethodGet {
		if _, has := m["author"]; !has {
			m["author"] = qaAuthor
		}
	}
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	if method == http.MethodDelete && !strings.Contains(path, "author=") {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "author=" + qaAuthor
	}
	req, _ := http.NewRequestWithContext(u.ctx, method, u.base+path, rd)
	req.Header.Set("Authorization", "Bearer "+u.token)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		u.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func (u *U) api(method, path string, body, out any) {
	code, b := u.apiStatus(method, path, body)
	if code/100 != 2 {
		u.Fatalf("%s %s: %d %s", method, path, code, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			u.Fatalf("%s %s: ответ не разобран: %v: %s", method, path, err, b)
		}
	}
}

func (u *U) project(key, name string) {
	u.api("POST", "/api/projects", map[string]any{"key": key, "name": name}, nil)
}

func (u *U) workflow(name string, statuses []workflow.WStatus, tr []workflow.Transition) int64 {
	var wf struct {
		ID int64 `json:"id"`
	}
	u.api("POST", "/api/workflows", map[string]any{"name": name, "statuses": statuses, "transitions": tr}, &wf)
	return wf.ID
}

func (u *U) projectWithWorkflow(key, name string, wf int64) {
	u.api("POST", "/api/projects", map[string]any{"key": key, "name": name, "workflow_id": wf}, nil)
}

// Goes to the backlog like the UI; a status in extra follows as a PATCH.
func (u *U) task(project, title string, extra map[string]any) *service.TaskDTO {
	body := map[string]any{"title": title, "project": project}
	status := ""
	for k, v := range extra {
		if k == "status" {
			status = v.(string)
			continue
		}
		body[k] = v
	}
	var t service.TaskDTO
	u.api("POST", "/api/tasks", body, &t)
	if status != "" {
		u.patch(t.ID, map[string]any{"status": status})
		return u.get(t.ID)
	}
	return &t
}

func (u *U) patch(id int64, fields map[string]any) {
	u.api("PATCH", fmt.Sprintf("/api/tasks/%d", id), fields, nil)
}

func (u *U) get(id int64) *service.TaskDTO {
	var t service.TaskDTO
	u.api("GET", fmt.Sprintf("/api/tasks/%d", id), nil, &t)
	return &t
}

func (u *U) sprint(project, name string, extra map[string]any) *store.Sprint {
	body := map[string]any{"name": name}
	for k, v := range extra {
		body[k] = v
	}
	var sp store.Sprint
	u.api("POST", "/api/sprints", body, &sp)
	return &sp
}

func (u *U) startSprint(id int64) {
	u.api("POST", fmt.Sprintf("/api/sprints/%d/start", id), map[string]any{}, nil)
}

func (u *U) getSprint(id int64) *service.SprintDTO {
	var out struct {
		Sprint service.SprintDTO `json:"sprint"`
	}
	u.api("GET", fmt.Sprintf("/api/sprints/%d", id), nil, &out)
	return &out.Sprint
}

func jsq(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func (u *U) evalErr(expr string, out any) error {
	ctx, cancel := context.WithTimeout(u.ctx, waitTimeout())
	defer cancel()
	r, err := u.p.eval(ctx, expr, true)
	if err != nil {
		return err
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

func (u *U) js(expr string, out any) {
	if err := u.evalErr(expr, out); err != nil {
		u.Fatalf("%v\nвыражение: %s", err, expr)
	}
}

func (u *U) jsStr(expr string) string {
	var s string
	u.js(expr, &s)
	return s
}

func (u *U) jsBool(expr string) bool {
	var b bool
	u.js(expr, &b)
	return b
}

func (u *U) jsInt(expr string) int {
	var f float64
	u.js(expr, &f)
	return int(f)
}

func (u *U) wait(desc, expr string) { u.waitFor(desc, expr, waitTimeout()) }

func (u *U) waitFor(desc, expr string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	var last any
	var lastErr error
	for {
		lastErr = u.evalErr("!!("+expr+")", &last)
		if lastErr == nil && last == true {
			return
		}
		if time.Now().After(deadline) {
			u.Fatalf("не дождались за %v: %s\nусловие: %s\nпоследнее: %v %v\nадрес: %s\nтост: %q",
				timeout, desc, expr, last, lastErr, u.url(), u.toast())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (u *U) never(desc, expr string, d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		var v any
		if u.evalErr("!!("+expr+")", &v) == nil && v == true {
			u.Fatalf("случилось то, чего не должно: %s\nусловие: %s\nтост: %q", desc, expr, u.toast())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (u *U) url() string {
	var s string
	u.evalErr("location.pathname + location.search", &s)
	return s
}

func (u *U) toast() string {
	var s string
	u.evalErr(`(document.getElementById("toast") || {}).textContent || ""`, &s)
	return s
}

// bad means red; each record counts for one wait.
func (u *U) waitToast(sub string, bad bool) {
	deadline := time.Now().Add(waitTimeout())
	var recs []toastRec
	var err error
	for {
		var doc string
		doc, recs, err = u.toastLog()
		if err == nil {
			if doc != u.toastDoc {
				u.toastDoc, u.toastIdx = doc, 0
			}
			for i := u.toastIdx; i < len(recs); i++ {
				if recs[i].At >= u.actAt-50 && recs[i].Bad == bad && strings.Contains(recs[i].Text, sub) {
					u.toastIdx = i + 1
					return
				}
			}
		}
		if time.Now().After(deadline) {
			u.Fatalf("не дождались за %v: тост %q (ошибка: %v)\nжурнал тостов: %+v %v\nадрес: %s",
				waitTimeout(), sub, bad, recs, err, u.url())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (u *U) neverToast(desc string, d time.Duration) {
	deadline := time.Now().Add(d)
	for {
		_, recs, err := u.toastLog()
		if err == nil {
			for _, r := range recs {
				if r.At >= u.actAt-50 {
					u.Fatalf("случилось то, чего не должно: %s\nтост: %q", desc, r.Text)
				}
			}
		}
		if !time.Now().Before(deadline) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (u *U) markNav() string {
	tok := strconv.FormatInt(time.Now().UnixNano(), 36)
	u.js("window.__qaDoc = "+jsq(tok), nil)
	return tok
}

func (u *U) waitNav(tok string) {
	u.wait("переход на новую страницу",
		fmt.Sprintf(`window.__qaDoc !== %s && document.readyState === "complete"`, jsq(tok)))
}

func (u *U) nav(action func()) {
	tok := u.markNav()
	action()
	u.waitNav(tok)
}

func (u *U) open(path string) {
	tok := u.markNavSafe()
	var r struct {
		ErrorText string `json:"errorText"`
	}
	if err := u.p.call(u.ctx, "Page.navigate", map[string]any{"url": u.base + path}, &r); err != nil || r.ErrorText != "" {
		u.Fatalf("переход на %s: %v %s", path, err, r.ErrorText)
	}
	u.waitNav(tok)
}

// Also on about:blank, which has no window of its own yet.
func (u *U) markNavSafe() string {
	tok := strconv.FormatInt(time.Now().UnixNano(), 36)
	u.evalErr("window.__qaDoc = "+jsq(tok), nil)
	return tok
}

func (u *U) login() { u.loginUser("owner", "owner-password-1") }

func (u *U) viewport(w, h int) {
	err := u.p.call(u.ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": w, "height": h, "deviceScaleFactor": 1, "mobile": w < 700,
	}, nil)
	if err != nil {
		u.Fatalf("размер окна: %v", err)
	}
}

// An error if missing, invisible or covered.
const pointJS = `((sel) => {
  const el = document.querySelector(sel);
  if (!el) return {err: "нет элемента " + sel};
  el.scrollIntoView({block: "center", inline: "center"});
  const r = el.getBoundingClientRect();
  if (!r.width || !r.height) return {err: "элемент невидим: " + sel};
  const x = r.left + r.width / 2, y = r.top + r.height / 2;
  const top = document.elementFromPoint(x, y);
  if (top && top !== el && !el.contains(top) && !top.contains(el) && !(el.labels && [...el.labels].some((l) => l.contains(top))))
    return {err: "элемент " + sel + " перекрыт: " + top.outerHTML.slice(0, 160)};
  return {x, y};
})(%s)`

func (u *U) point(sel string) (float64, float64) {
	var pt struct {
		X, Y float64
		Err  string
	}
	deadline := time.Now().Add(waitTimeout())
	for {
		err := u.evalErr(fmt.Sprintf(pointJS, jsq(sel)), &pt)
		if err == nil && pt.Err == "" {
			return pt.X, pt.Y
		}
		if time.Now().After(deadline) {
			u.Fatalf("щелчок: %v %s", err, pt.Err)
		}
		pt.Err = ""
		time.Sleep(50 * time.Millisecond)
	}
}

func (u *U) click(sel string) {
	// On a phone most issue fields are folded, so one more press (see ui_issue_fold_test.go).
	if strings.Contains(sel, "[data-field=") || strings.Contains(sel, "[data-sprint-past") {
		u.js(`(() => { const r = document.querySelector(`+jsq(sel)+`), b = document.querySelector("[data-more-fields]");
  if (r && b && !r.getClientRects().length && b.getAttribute("aria-expanded") !== "true") b.click(); })()`, nil)
	}
	// Backlog row actions appear under the pointer, on a phone behind "…".
	var over []float64
	u.js(`(() => { const el = document.querySelector(`+jsq(sel)+`), row = el && el.closest("li.row");
  if (!row || el === row || getComputedStyle(el).pointerEvents !== "none" && el.getClientRects().length) return null;
  const more = row.querySelector(".row-more");
  if (more && more.getClientRects().length && !row.classList.contains("acts-open")) more.click();
  row.scrollIntoView({ block: "center" });
  const r = row.getBoundingClientRect();
  return [r.left + 40, r.top + r.height / 2]; })()`, &over)
	if len(over) == 2 {
		u.p.call(u.ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": over[0], "y": over[1]}, nil)
	}
	x, y := u.point(sel)
	u.actAt = time.Now().UnixMilli()
	for _, typ := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
		params := map[string]any{"type": typ, "x": x, "y": y}
		if typ != "mouseMoved" {
			params["button"] = "left"
			params["clickCount"] = 1
		}
		if err := u.p.call(u.ctx, "Input.dispatchMouseEvent", params, nil); err != nil {
			u.Fatalf("щелчок по %s: %v", sel, err)
		}
	}
}

// Under load a click is sometimes lost and repeats after lostClickGrace. Only for opens done in the handler
// itself: an open after a request (nextSprintName, pickers) would run twice, so use click and wait there.
func (u *U) clickUntil(sel, desc, expr string) {
	for i := 0; i < 3; i++ {
		u.click(sel)
		deadline := time.Now().Add(lostClickGrace)
		for time.Now().Before(deadline) {
			var ok bool
			if u.evalErr("!!("+expr+")", &ok) == nil && ok {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	u.wait(desc, expr)
}

const lostClickGrace = 1500 * time.Millisecond

func (u *U) fill(sel, text string) {
	u.click(sel)
	u.js(fmt.Sprintf(`(() => { const el = document.querySelector(%s); el.focus(); if (el.select) el.select(); })()`, jsq(sel)), nil)
	if text == "" {
		u.key("Backspace")
		return
	}
	if err := u.p.call(u.ctx, "Input.insertText", map[string]any{"text": text}, nil); err != nil {
		u.Fatalf("ввод в %s: %v", sel, err)
	}
}

func (u *U) setValue(sel, v string) {
	var res string
	u.js(fmt.Sprintf(`(() => { const el = document.querySelector(%s); if (!el) return "нет элемента";
  el.focus(); el.value = %s; if (el.value !== %s) return "нет значения " + %s + " среди " + [...(el.options || [])].map((o) => o.value).join(",");
  el.dispatchEvent(new Event("input", {bubbles: true})); el.dispatchEvent(new Event("change", {bubbles: true})); return ""; })()`,
		jsq(sel), jsq(v), jsq(v), jsq(v)), &res)
	if res != "" {
		u.Fatalf("%s: %s", sel, res)
	}
}

var keyDefs = map[string]struct {
	key, code, text string
	vk, mod         int
}{
	"Enter":          {"Enter", "Enter", "\r", 13, 0},
	"Ctrl+Enter":     {"Enter", "Enter", "", 13, 2},
	"Escape":         {"Escape", "Escape", "", 27, 0},
	"Backspace":      {"Backspace", "Backspace", "", 8, 0},
	"Tab":            {"Tab", "Tab", "", 9, 0},
	"ArrowDown":      {"ArrowDown", "ArrowDown", "", 40, 0},
	"ArrowUp":        {"ArrowUp", "ArrowUp", "", 38, 0},
	"ArrowLeft":      {"ArrowLeft", "ArrowLeft", "", 37, 0},
	"Alt+ArrowUp":    {"ArrowUp", "ArrowUp", "", 38, 1},
	"Alt+ArrowDown":  {"ArrowDown", "ArrowDown", "", 40, 1},
	"Alt+ArrowLeft":  {"ArrowLeft", "ArrowLeft", "", 37, 1},
	"Alt+ArrowRight": {"ArrowRight", "ArrowRight", "", 39, 1},
	" ":              {" ", "Space", " ", 32, 0},
	"?":              {"?", "Slash", "?", 191, 8},
	"/":              {"/", "Slash", "/", 191, 0},
	"Delete":         {"Delete", "Delete", "", 46, 0},
	"Shift+A":        {"A", "KeyA", "A", 65, 8},
	"Ctrl+Z":         {"z", "KeyZ", "", 90, 2},
	"Ctrl+S":         {"s", "KeyS", "", 83, 2},
	"Ctrl+Space":     {" ", "Space", "", 32, 2},
}

// With the physical code (e.code).
func (u *U) key(name string) {
	d, ok := keyDefs[name]
	if !ok {
		if len(name) != 1 {
			u.Fatalf("неизвестная клавиша %q", name)
		}
		up := strings.ToUpper(name)
		d.key, d.code, d.text, d.vk = name, "Key"+up, name, int(up[0])
	}
	u.actAt = time.Now().UnixMilli()
	down := map[string]any{"type": "keyDown", "key": d.key, "code": d.code, "windowsVirtualKeyCode": d.vk, "modifiers": d.mod}
	if d.text != "" {
		down["text"] = d.text
	} else {
		down["type"] = "rawKeyDown"
	}
	for _, params := range []map[string]any{down, {"type": "keyUp", "key": d.key, "code": d.code, "windowsVirtualKeyCode": d.vk, "modifiers": d.mod}} {
		if err := u.p.call(u.ctx, "Input.dispatchKeyEvent", params, nil); err != nil {
			u.Fatalf("клавиша %s: %v", name, err)
		}
	}
}

// Real touches: Input.synthesizeScrollGesture with touch does not scroll in headless.
func (u *U) swipe(x, y, dx float64) {
	touch := func(typ string, pts []map[string]any) {
		if err := u.p.call(u.ctx, "Input.dispatchTouchEvent", map[string]any{"type": typ, "touchPoints": pts}, nil); err != nil {
			u.Fatalf("касание %s: %v", typ, err)
		}
	}
	touch("touchStart", []map[string]any{{"x": x, "y": y}})
	const steps = 10
	for i := 1; i <= steps; i++ {
		touch("touchMove", []map[string]any{{"x": x + dx*float64(i)/steps, "y": y}})
	}
	touch("touchEnd", []map[string]any{})
}

// confirm is always accepted.
func (u *U) answerDialogs(promptText string) {
	u.js(`sessionStorage.setItem("__dlgText", `+jsq(promptText)+`)`, nil)
}

func (u *U) manualDialogs() { u.js(`sessionStorage.setItem("__dlgManual", "1")`, nil) }

func (u *U) dismissNextDialog() { u.js(`sessionStorage.setItem("__dlgDismiss", "1")`, nil) }

func (u *U) dialogs() []string {
	var in []string
	u.js(`JSON.parse(sessionStorage.getItem("__dlg") || "[]")`, &in)
	u.p.mu.Lock()
	defer u.p.mu.Unlock()
	return append(append([]string(nil), u.p.dialogs...), in...)
}

func (u *U) attach(sel string, files ...string) {
	ctx, cancel := context.WithTimeout(u.ctx, waitTimeout())
	defer cancel()
	r, err := u.p.eval(ctx, "document.querySelector("+jsq(sel)+")", false)
	if err != nil || r.Result.ObjectID == "" {
		u.Fatalf("поле файла %s: %v", sel, err)
	}
	if err := u.p.call(ctx, "DOM.setFileInputFiles", map[string]any{"files": files, "objectId": r.Result.ObjectID}, nil); err != nil {
		u.Fatalf("файлы в %s: %v", sel, err)
	}
}

func (u *U) count(sel string) int {
	return u.jsInt(fmt.Sprintf("document.querySelectorAll(%s).length", jsq(sel)))
}

// "" means no element
func (u *U) text(sel string) string {
	return u.jsStr(fmt.Sprintf(`(() => { const el = document.querySelector(%s); return el ? el.textContent.replace(/\s+/g, " ").trim() : ""; })()`, jsq(sel)))
}

func cardSel(id int64) string { return fmt.Sprintf(`.board article.card[data-id="%d"]`, id) }

func (u *U) inCol(taskID int64, status string) string {
	return fmt.Sprintf(`!!document.querySelector('.board .col[data-drop-status="%s"] article.card[data-id="%d"]')`, status, taskID)
}

// data-drop-status or data-drop-cat
func (u *U) colOf(id int64) string {
	return u.jsStr(fmt.Sprintf(`(() => { const c = document.querySelector(%s); const col = c && c.closest(".col");
  return col ? (col.dataset.dropStatus || col.dataset.dropCat) : ""; })()`, jsq(cardSel(id))))
}

// refresh replaces innerHTML, so the mark is gone while the document stays.
func (u *U) refreshMark() {
	u.js(`document.getElementById("main").firstElementChild.dataset.qaStale = "1"; window.__qaSame = 1`, nil)
}

func (u *U) waitRefreshed(desc string) {
	u.waitFor("автообновление: "+desc,
		`window.__qaSame === 1 && !document.querySelector("#main [data-qa-stale]")`, refreshWait())
}
