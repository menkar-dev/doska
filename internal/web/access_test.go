package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

type accessWorld struct {
	a, b, adm *sess
	dID, tID  int64 // задача DOSKA и задача TRACKER
	sprintID  int64
}

// accessSetup: DOSKA и TRACKER по задаче в одном спринте; A — editor DOSKA, B — viewer TRACKER.
func accessSetup(t *testing.T) (*accessWorld, *store.Store) {
	t.Helper()
	srv, st := usersServer(t)
	ctx := context.Background()
	for _, p := range []string{"doska", "tracker"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: p, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	three, five := 3, 5
	d, err := st.Create(ctx, store.NewTask{Title: "doska secret-d", Project: "doska", Points: &three, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	tt, err := st.Create(ctx, store.NewTask{Title: "tracker secret-t", Project: "tracker", Points: &five, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	sp, err := st.CreateSprint(ctx, store.SprintInput{Name: store.Ptr("Sprint X"), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{d.ID, tt.ID} {
		if _, err := st.Update(ctx, id, store.Patch{Sprint: store.Ptr(store.Itoa(sp.ID)), Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Link(ctx, d.ID, "blocks", tt.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Comment(ctx, tt.ID, "claude", "hello @alice"); err != nil {
		t.Fatal(err)
	}
	ua, _ := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"})
	ub, _ := st.CreateUser(ctx, store.UserInput{Username: "bob", Password: "bob-password-123"})
	st.SetMember(ctx, "doska", ua.ID, store.RoleEditor)
	st.SetMember(ctx, "tracker", ub.ID, store.RoleViewer)
	w := &accessWorld{dID: d.ID, tID: tt.ID, sprintID: sp.ID,
		a: mustLogin(t, srv, "alice", "alice-password-1"), b: mustLogin(t, srv, "bob", "bob-password-123"),
		adm: mustLogin(t, srv, "owner", "owner-password-1")}
	w.a.srv, w.b.srv, w.adm.srv = srv, srv, srv
	return w, st
}

func TestVisibilityEverywhere(t *testing.T) {
	w, _ := accessSetup(t)
	dKey, tKey := fmt.Sprint(w.dID), fmt.Sprint(w.tID)
	cases := []struct {
		who          *sess
		name         string
		see, hide    string // подстроки: есть и нет в ответе
		hiddenTaskID string
	}{
		{w.a, "alice", "secret-d", "secret-t", tKey},
		{w.b, "bob", "secret-t", "secret-d", dKey},
	}
	for _, c := range cases {
		for _, path := range []string{
			"/api/tasks", "/api/tasks?backlog=1", "/api/tasks?q=secret", "/api/search?jql=" + "project%20is%20not%20empty",
			"/api/search?jql=text~secret", "/api/summary", "/api/activity", "/api/projects", "/api/status", "/api/dashboard",
			"/api/sprints/" + fmt.Sprint(w.sprintID), "/api/tasks/" + fmt.Sprint(c.hiddenTaskID) + "x",
		} {
			code, out := c.who.do(t, "GET", path, nil)
			if code >= 500 {
				t.Errorf("%s %s: %d %s", c.name, path, code, out)
			}
			if strings.Contains(string(out), c.hide) {
				t.Errorf("%s %s: виден чужой текст %q: %s", c.name, path, c.hide, out)
			}
		}
		// Чужая задача по номеру — 404 везде, где есть задача.
		for _, p := range []string{"/api/tasks/%s", "/api/tasks/%s/attachments", "/api/tasks/%s/worklog", "/api/tasks/%s/watchers"} {
			c.who.want(t, "GET", fmt.Sprintf(p, c.hiddenTaskID), nil, 404)
		}
		c.who.want(t, "GET", "/browse/"+c.hiddenTaskID, nil, 404)
		c.who.want(t, "PATCH", "/api/tasks/"+c.hiddenTaskID, map[string]any{"title": "x"}, 404)
		c.who.want(t, "POST", "/api/tasks/"+c.hiddenTaskID+"/comments", map[string]any{"text": "x"}, 404)
	}
	// Список — только своё.
	var list struct {
		Tasks []service.TaskDTO `json:"items"`
	}
	json.Unmarshal(w.a.want(t, "GET", "/api/tasks", nil, 200), &list)
	if len(list.Tasks) != 1 || list.Tasks[0].ID != w.dID {
		t.Fatalf("alice видит %+v", list.Tasks)
	}
	// Связь на скрытую задачу — пустая ссылка без номера и заголовка.
	out := w.a.want(t, "GET", "/api/tasks/"+dKey, nil, 200)
	if strings.Contains(string(out), "secret-t") {
		t.Errorf("заголовок скрытой задачи в связях: %s", out)
	}
	var det service.TaskDetailDTO
	json.Unmarshal(out, &det)
	if len(det.Relations.Blocks) != 1 || !det.Relations.Blocks[0].Hidden || det.Relations.Blocks[0].ID != 0 {
		t.Errorf("связь не скрыта: %+v", det.Relations.Blocks)
	}
	// Спринт общий, суммы — по видимым задачам.
	var sp store.Sprint
	spGet := func(who *sess) store.Sprint {
		var v struct{ store.Sprint }
		raw := who.want(t, "GET", "/api/sprints/"+fmt.Sprint(w.sprintID), nil, 200)
		if json.Unmarshal(raw, &v) != nil || v.ID == 0 {
			var o struct{ Sprint store.Sprint }
			json.Unmarshal(raw, &o)
			return o.Sprint
		}
		return v.Sprint
	}
	sp = spGet(w.a)
	if sp.Points != 3 || sp.Tasks != 1 {
		t.Errorf("спринт у alice: %+v", sp)
	}
	sp = spGet(w.b)
	if sp.Points != 5 || sp.Tasks != 1 {
		t.Errorf("спринт у bob: %+v", sp)
	}
	sp = spGet(w.adm)
	if sp.Points != 8 || sp.Tasks != 2 {
		t.Errorf("спринт у администратора: %+v", sp)
	}
	// Проекты.
	var pr struct {
		Projects []service.ProjectDTO `json:"items"`
	}
	json.Unmarshal(w.b.want(t, "GET", "/api/projects", nil, 200), &pr)
	if len(pr.Projects) != 1 || pr.Projects[0].Key != "tracker" {
		t.Errorf("проекты bob: %+v", pr.Projects)
	}
	w.b.want(t, "GET", "/api/projects/doska/versions", nil, 404)
	w.a.want(t, "GET", "/api/reports/flow?project=tracker", nil, 404)
	w.a.want(t, "GET", "/api/roadmap?project=tracker", nil, 404)
	w.a.want(t, "GET", "/api/activity?project=tracker", nil, 404)
}

func TestRolesWrite(t *testing.T) {
	w, _ := accessSetup(t)
	dKey, tKey := fmt.Sprint(w.dID), fmt.Sprint(w.tID)
	// viewer ничего не пишет.
	w.b.want(t, "PATCH", "/api/tasks/"+tKey, map[string]any{"title": "x"}, 403)
	w.b.want(t, "POST", "/api/tasks/"+tKey+"/comments", map[string]any{"text": "x"}, 403)
	w.b.want(t, "POST", "/api/tasks", map[string]any{"title": "x", "project": "tracker"}, 403)
	w.b.want(t, "POST", "/api/tasks/"+tKey+"/worklog", map[string]any{"time": "1h"}, 403)
	w.b.want(t, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{w.tID}, "category": "active"}, 403)
	w.b.want(t, "POST", "/api/tasks/"+tKey+"/move", map[string]any{}, 403)
	// Создать в чужом проекте — 404.
	w.b.want(t, "POST", "/api/tasks", map[string]any{"title": "x", "project": "doska"}, 404)
	// editor пишет в своём, не в чужом.
	w.a.want(t, "PATCH", "/api/tasks/"+dKey, map[string]any{"title": "renamed secret-d"}, 200)
	w.a.want(t, "POST", "/api/tasks/"+dKey+"/comments", map[string]any{"text": "ok"}, 201)
	w.a.want(t, "POST", "/api/tasks", map[string]any{"title": "n", "project": "doska"}, 201)
	w.a.want(t, "POST", "/api/tasks/"+dKey+"/links", map[string]any{"type": "relates_to", "to": w.tID}, 404)
	// Настройки — только администратор.
	for _, c := range []struct {
		m, p string
		body any
	}{
		{"POST", "/api/projects", map[string]any{"key": "zzz"}}, {"POST", "/api/sprints", map[string]any{"name": "Sprint Z"}},
		{"POST", "/api/labels", map[string]any{"key": "zzz"}}, {"POST", "/api/workflows", map[string]any{"name": "zzz"}},
		{"POST", "/api/sprints/" + fmt.Sprint(w.sprintID) + "/start", map[string]any{}}, {"GET", "/api/audit", nil},
	} {
		w.a.want(t, c.m, c.p, c.body, 403)
	}
	w.adm.want(t, "PATCH", "/api/tasks/"+tKey, map[string]any{"title": "by admin"}, 200)
}

func TestInboxIsPersonalAndVisible(t *testing.T) {
	w, st := accessSetup(t)
	// Упоминание alice в видимой ей задаче и в скрытой.
	ctx := context.Background()
	st.Watch(ctx, w.dID, "alice", true)
	st.Watch(ctx, w.tID, "alice", true)
	st.Comment(ctx, w.dID, "claude", "ping @alice visible")
	st.Comment(ctx, w.tID, "claude", "ping @alice hidden-text")
	out := string(w.a.want(t, "GET", "/api/notifications", nil, 200))
	if strings.Contains(out, "hidden-text") || !strings.Contains(out, "visible") {
		t.Errorf("входящие alice: %s", out)
	}
	out = string(w.b.want(t, "GET", "/api/notifications", nil, 200))
	if strings.Contains(out, "visible") || strings.Contains(out, "hidden-text") {
		t.Errorf("чужие уведомления у bob: %s", out)
	}
}

func TestAdminUsersAPIAndSecrets(t *testing.T) {
	w, st := accessSetup(t)
	var logs strings.Builder
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	const pw = "s3cret-Pass-word-xyz"
	// Не администратор не видит и не правит пользователей и настройки.
	w.a.want(t, "GET", "/api/users", nil, 403)
	w.a.want(t, "POST", "/api/users", map[string]any{"username": "mallory", "password": pw}, 403)
	w.a.want(t, "PUT", "/api/projects/doska/members", map[string]any{"user_id": 1, "role": "editor"}, 403)
	w.a.want(t, "GET", "/settings", nil, 403)
	w.a.want(t, "GET", "/settings/projects/doska", nil, 403)
	w.a.want(t, "GET", "/settings/workspace", nil, 403)
	w.a.want(t, "GET", "/settings/users", nil, 403)
	// Администратор заводит пользователя, даёт доступ; новый пользователь входит.
	var u store.User
	json.Unmarshal(w.adm.want(t, "POST", "/api/users", map[string]any{"username": "Erin", "name": "Erin E", "password": pw, "role": "member"}, 201), &u)
	w.adm.want(t, "PUT", "/api/projects/doska/members", map[string]any{"user_id": u.ID, "role": "viewer"}, 200)
	w.adm.want(t, "POST", "/api/users", map[string]any{"username": "erin", "password": pw}, 409)
	w.adm.want(t, "GET", "/settings/users", nil, 200)
	erin := mustLogin(t, w.adm.srv, "erin", pw)
	erin.want(t, "GET", "/api/tasks/"+fmt.Sprint(w.dID), nil, 200)
	erin.want(t, "PATCH", "/api/tasks/"+fmt.Sprint(w.dID), map[string]any{"title": "x"}, 403)
	// Страница задачи у viewer без формы комментария, у editor — с ней.
	if page := string(erin.want(t, "GET", "/browse/DSK-"+fmt.Sprint(w.dID), nil, 200)); strings.Contains(page, `data-form="comment"`) {
		t.Error("viewer видит форму комментария")
	}
	if page := string(w.a.want(t, "GET", "/browse/DSK-"+fmt.Sprint(w.dID), nil, 200)); !strings.Contains(page, `data-form="comment"`) {
		t.Error("editor не видит форму комментария")
	}
	// Смена своего пароля: неверный текущий — отказ; верный — старые входы мертвы.
	erin.want(t, "POST", "/api/account/password", map[string]any{"current": "nope-nope-nope", "password": "new-Pass-word-123"}, 400)
	erin.want(t, "POST", "/api/account/password", map[string]any{"current": pw, "password": "new-Pass-word-123"}, 200)
	erin.want(t, "GET", "/api/meta", nil, 401)
	if s, _ := loginAs(t, w.adm.srv, "erin", pw); s != nil {
		t.Error("старый пароль работает")
	}
	mustLogin(t, w.adm.srv, "erin", "new-Pass-word-123")
	// Сброс администратором.
	w.adm.want(t, "POST", fmt.Sprintf("/api/users/%d/password", u.ID), map[string]any{"password": "reset-Pass-word-9"}, 200)
	mustLogin(t, w.adm.srv, "erin", "reset-Pass-word-9")
	// Пароли и хэши не видны ни в одном ответе и ни в журнале.
	hash := ""
	st.DB.QueryRow(`SELECT pw_hash FROM users WHERE username = 'erin'`).Scan(&hash)
	if !strings.HasPrefix(hash, "$2") || strings.Contains(hash, "reset-Pass") {
		t.Fatalf("хэш: %q", hash)
	}
	for _, path := range []string{"/api/users", "/api/projects/doska/members", "/api/summary", "/api/meta", "/api/projects", "/settings/users", "/account",
		"/api/tasks", "/api/audit", "/api/activity"} {
		out := string(w.adm.want(t, "GET", path, nil, 200))
		for _, bad := range []string{pw, "new-Pass-word-123", "reset-Pass-word-9", hash, "pw_hash", "$2a$", "$2b$"} {
			if strings.Contains(out, bad) {
				t.Errorf("%s: в ответе %q", path, bad)
			}
		}
	}
	if l := logs.String(); strings.Contains(l, pw) || strings.Contains(l, hash) || strings.Contains(l, "new-Pass-word") {
		t.Errorf("пароль или хэш в журнале: %s", l)
	}
	// Отключение: сессия мертва сразу, вход закрыт.
	live := mustLogin(t, w.adm.srv, "erin", "reset-Pass-word-9")
	w.adm.want(t, "PATCH", fmt.Sprintf("/api/users/%d", u.ID), map[string]any{"disabled": true}, 200)
	live.want(t, "GET", "/api/meta", nil, 401)
	if s, _ := loginAs(t, w.adm.srv, "erin", "reset-Pass-word-9"); s != nil {
		t.Error("отключённый вошёл")
	}
}

func TestReviewAttacks(t *testing.T) {
	w, st := accessSetup(t)
	ctx := context.Background()
	dKey, tKey := fmt.Sprint(w.dID), fmt.Sprint(w.tID)
	journal := func(id int64) int {
		d, err := st.Detail(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return len(d.Log)
	}
	before := journal(w.tID)

	// 1. #id в markdown не раскрывает заголовок невидимой задачи.
	w.a.want(t, "POST", "/api/tasks/"+dKey+"/comments", map[string]any{"text": "look #" + tKey + " and TRC-1"}, 201)
	if page := string(w.a.want(t, "GET", "/browse/DSK-"+dKey, nil, 200)); strings.Contains(page, "secret-t") {
		t.Error("заголовок скрытой задачи в markdown")
	}
	// 2. Перенос в невидимый проект и на проект viewer.
	w.a.want(t, "PATCH", "/api/tasks/"+dKey, map[string]any{"project": "tracker"}, 404)
	w.a.want(t, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{w.dID}, "project": "tracker"}, 400)
	if got, _ := st.Get(ctx, w.dID); got.Project != "doska" {
		t.Errorf("задача уехала в %q", got.Project)
	}
	// 3. parent / blocked_by / связь на скрытую задачу.
	for _, c := range []struct {
		m, p string
		b    any
	}{
		{"POST", "/api/tasks", map[string]any{"title": "x", "project": "doska", "blocked_by": []int64{w.tID}}},
		{"POST", "/api/tasks", map[string]any{"title": "x", "project": "doska", "parent": w.tID}},
		{"PATCH", "/api/tasks/" + dKey, map[string]any{"type": "subtask", "parent": w.tID}},
		{"PATCH", "/api/tasks/" + dKey, map[string]any{"parent": "TRC-1"}},
		{"POST", "/api/tasks/" + dKey + "/links", map[string]any{"type": "blocks", "to": w.tID}},
	} {
		out := w.a.want(t, c.m, c.p, c.b, 404)
		if strings.Contains(string(out), "secret-t") {
			t.Errorf("%s %s: отказ раскрывает заголовок: %s", c.m, c.p, out)
		}
	}
	// Оракул существования: скрытый и несуществующий ключ отвечают одинаково.
	hid := string(w.a.want(t, "GET", "/api/tasks/TRC-1", nil, 404))
	non := string(w.a.want(t, "GET", "/api/tasks/TRC-99", nil, 404))
	if strings.ReplaceAll(hid, "TRC-1", "X") != strings.ReplaceAll(non, "TRC-99", "X") {
		t.Errorf("оракул: %q vs %q", hid, non)
	}
	if after := journal(w.tID); after != before {
		t.Errorf("журнал скрытой задачи изменился: %d → %d", before, after)
	}
}

func TestRedactLogFailsClosed(t *testing.T) {
	w, st := accessSetup(t)
	_ = w
	alice, _ := st.UserByName(context.Background(), "alice")
	p, _ := st.PrincipalFor(context.Background(), alice)
	ctx := store.WithPrincipal(context.Background(), p)
	in := []store.Entry{
		{ID: 1, Kind: "event", Text: "Спринт: бэклог → Sprint X"},
		{ID: 2, Kind: "event", Text: "Блокер TRC-1 «tracker secret-t» закрыт"},
		{ID: 3, Kind: "event", Text: "Проект: doska → tracker"},
		{ID: 4, Kind: "event", Text: "Ключ: ZZZ-5 → DSK-1"},
		{ID: 5, Kind: "event", Text: "#2 «tracker secret-t»"},
		{ID: 6, Kind: "event", Text: "Связь: DSK-1 «doska secret-d»"},
		{ID: 7, Kind: "comment", Text: "обычный комментарий TRC-1"},
	}
	var got []int64
	seen, err := st.RedactLog(ctx, in)
	store.Must(t, err)
	for _, e := range seen {
		got = append(got, e.ID)
	}
	if fmt.Sprint(got) != "[1 6 7]" {
		t.Errorf("осталось %v, ждали [1 6 7]", got)
	}
}

// Сбой базы при скрытии — 500, а не 200 с пустым или неполным списком; оборванный клиентом запрос в журнал не идёт.
func TestRedactLogFailureIsAnError(t *testing.T) {
	w, st := accessSetup(t)
	bg := context.Background()
	alice, _ := st.UserByName(bg, "alice")
	p, _ := st.PrincipalFor(bg, alice)
	ctx := store.WithPrincipal(bg, p)
	in := []store.Entry{{ID: 1, Kind: "comment", Text: "x"}, {ID: 2, Kind: "event", Text: "ZZZ-5"}}

	gone, cancel := context.WithCancel(ctx)
	cancel()
	if out, err := st.RedactLog(gone, in); len(out) != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("отменённый запрос: %v %v", out, err)
	}

	if _, err := st.Comment(bg, w.dID, "claude", "hello @alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO entries (task_id, kind, author, text, at) SELECT task_id, 'event', 'claude', 'ZZZ-5', at FROM entries WHERE task_id = ? AND kind = 'comment'`, w.dID); err != nil {
		t.Fatal(err)
	}
	card := "/api/v1/issues/" + fmt.Sprint(w.dID) + "?log_kinds=all"
	paths := []string{"/api/v1/activity", "/activity", card}
	for _, u := range paths {
		w.a.want(t, "GET", u, nil, 200)
	}
	if _, err := st.DB.Exec(`ALTER TABLE task_keys RENAME TO task_keys_gone`); err != nil {
		t.Fatal(err)
	}
	if out, err := st.RedactLog(ctx, in); len(out) != 0 || err == nil {
		t.Errorf("сбой посреди журнала: %v %v", out, err)
	}
	if out, err := st.RedactLog(bg, in); len(out) != 2 || err != nil {
		t.Errorf("общий токен: %v %v", out, err)
	}
	for _, u := range paths {
		w.a.want(t, "GET", u, nil, 500)
	}
}

// Число, которому не поместиться в номер задачи, — неразобранная ссылка, а не сбой базы.
func TestRedactLogHugeSeq(t *testing.T) {
	_, st := accessSetup(t)
	alice, _ := st.UserByName(context.Background(), "alice")
	p, _ := st.PrincipalFor(context.Background(), alice)
	out, err := st.RedactLog(store.WithPrincipal(context.Background(), p), []store.Entry{
		{ID: 1, Kind: "event", Text: "«REL-20260101001»"}, {ID: 2, Kind: "event", Text: "#99999999999999999999"}, {ID: 3, Kind: "event", Text: "DSK-1"}})
	if err != nil || len(out) != 1 || out[0].ID != 3 {
		t.Errorf("осталось %v, %v", out, err)
	}
}

func TestLogFailureSkipsCancelled(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	r := httptest.NewRequest("GET", "/", nil)
	gone, cancel := context.WithCancel(r.Context())
	cancel()
	writeErr(httptest.NewRecorder(), r.WithContext(gone), fmt.Errorf("read: %w", context.Canceled))
	uiErr(httptest.NewRecorder(), r.WithContext(gone), context.Canceled)
	if buf.Len() != 0 {
		t.Errorf("отмена клиентом в журнале: %s", buf.String())
	}
	writeErr(httptest.NewRecorder(), r, errors.New("disk gone"))
	uiErr(httptest.NewRecorder(), r.WithContext(gone), errors.New("disk lost"))
	if s := buf.String(); !strings.Contains(s, "disk gone") || !strings.Contains(s, "disk lost") {
		t.Errorf("сбой не записан: %q", s)
	}
}

func TestReviewMisc(t *testing.T) {
	w, _ := accessSetup(t)
	tKey := fmt.Sprint(w.tID)
	w.b.want(t, "POST", "/api/admin/backup", nil, 403)
	w.b.want(t, "POST", "/api/tasks/"+tKey+"/watch", map[string]any{}, 403)
	if out := string(w.a.want(t, "GET", "/api/workflows", nil, 200)); strings.Contains(out, "tracker") {
		t.Errorf("процессы называют скрытый проект: %s", out)
	}
	if out := string(w.a.want(t, "GET", "/api/meta", nil, 200)); strings.Contains(out, "tracker") {
		t.Errorf("meta называет скрытый проект: %s", out)
	}
	for _, p := range []string{"/api/jql/suggest?q=project%20%3D%20&pos=10", "/api/command/suggest?q=epic%20&pos=5"} {
		if out := string(w.a.want(t, "GET", p, nil, 200)); strings.Contains(out, "tracker") || strings.Contains(out, "TRC") {
			t.Errorf("%s: подсказка называет скрытое: %s", p, out)
		}
	}
	// Токен агента не управляет пользователями.
	if code, _ := asAgent(t, w.a.srv, "POST", "/api/users", map[string]any{"username": "evil", "password": "evil-password-1", "role": "admin"}); code != 403 {
		t.Errorf("токен создал пользователя: %d", code)
	}
	if code, _ := asAgent(t, w.a.srv, "POST", "/api/users/1/password", map[string]any{"password": "evil-password-1"}); code != 403 {
		t.Errorf("токен сбросил пароль: %d", code)
	}
}

func TestLimiterAcquireIsAtomic(t *testing.T) {
	l := NewLimiter(10, time.Hour)
	var n atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Acquire("k") {
				n.Add(1)
			}
		}()
	}
	wg.Wait()
	if n.Load() != 10 {
		t.Errorf("прошло %d попыток при burst 10", n.Load())
	}
}

func TestRedactLogOldKeyOfHiddenPrefix(t *testing.T) {
	_, st := accessSetup(t)
	alice, _ := st.UserByName(context.Background(), "alice")
	p, _ := st.PrincipalFor(context.Background(), alice)
	ctx := store.WithPrincipal(context.Background(), p)
	id, err := store.ResolveRef(context.Background(), st.DB, "DSK-1")
	if err != nil {
		t.Fatal(err)
	}
	// задача alice когда-то жила в скрытом проекте под ключом TRC-77
	if _, err := st.DB.Exec(`INSERT INTO task_keys (key, task_id) VALUES ('TRC-77', ?)`, id); err != nil {
		t.Fatal(err)
	}
	out, err := st.RedactLog(ctx, []store.Entry{{ID: 1, Kind: "event", Text: "Ключ: TRC-77 → DSK-1"}})
	store.Must(t, err)
	if len(out) != 0 {
		t.Errorf("префикс скрытого проекта виден: %v", out)
	}
	if got := store.NormKeyRef("#trc-012"); got != "TRC-12" {
		t.Errorf("normKeyRef = %q", got)
	}
}

func TestFilterCountsRespectVisibility(t *testing.T) {
	w, _ := accessSetup(t)
	var f service.FilterDTO
	if err := json.Unmarshal(w.adm.want(t, "POST", "/api/filters", map[string]any{"name": "Hidden", "jql": "project = tracker"}, 201), &f); err != nil {
		t.Fatal(err)
	}
	counts := func(s *sess) int {
		var r struct {
			Counts map[string]int `json:"counts"`
		}
		if err := json.Unmarshal(s.want(t, "GET", "/api/filters?counts=1", nil, 200), &r); err != nil {
			t.Fatal(err)
		}
		return r.Counts[fmt.Sprint(f.ID)]
	}
	if n := counts(w.adm); n != 1 {
		t.Errorf("администратор: %d, ждали 1", n)
	}
	if n := counts(w.b); n != 1 {
		t.Errorf("участник TRACKER: %d, ждали 1", n)
	}
	if n := counts(w.a); n != 0 {
		t.Errorf("участник DOSKA видит %d задач скрытого проекта", n)
	}
}
