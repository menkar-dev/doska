package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func (e *runsEnv) human(t *testing.T, name, role string) int64 {
	t.Helper()
	var u service.UserDTO
	json.Unmarshal(e.admin.want(t, "POST", "/api/v1/users", map[string]any{"username": name, "password": "password-of-" + name, "role": role}, 201), &u)
	return u.ID
}

func (e *runsEnv) allow(t *testing.T, s *sess, id int64, on bool, code int) string {
	t.Helper()
	return string(s.want(t, "PUT", fmt.Sprintf("/api/v1/launch/people/%d", id), map[string]any{"on": on}, code))
}

// tryLaunch — кнопка и назначение от имени s; возвращает код кнопки.
func (e *runsEnv) tryLaunch(t *testing.T, s *sess) (int, string) {
	t.Helper()
	before := e.runs(t)
	id := e.task(t)
	s.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"assignee": "bot-dev-1"}, 200)
	if n := e.runs(t); n != before {
		return 0, "назначение запустило"
	}
	code, out := s.do(t, "POST", fmt.Sprintf("/api/v1/issues/%d/launch", id), map[string]any{"agent": "bot-dev-1"})
	return code, string(out)
}

// Общий токен → вход владельца без пароля → свой пароль владельцу или новый администратор → вход под ним. Ни сразу, ни
// после того, как владелец задал пароль, такой вход не запускает.
func TestSharedTokenCannotGrowLauncher(t *testing.T) {
	e := newRunsEnv(t, 5)
	ctx := context.Background()
	noPassword := func() { // свежая доска или база из копии, где пароля ещё не было
		t.Helper()
		if _, err := e.st.DB.Exec(`UPDATE users SET pw_hash = '' WHERE username = 'owner'`); err != nil {
			t.Fatal(err)
		}
	}
	noPassword()
	var ownerID int64
	e.st.DB.QueryRow(`SELECT id FROM users WHERE kind = 'owner'`).Scan(&ownerID)
	ownerPath := fmt.Sprintf("/api/v1/users/%d", ownerID)
	runners := e.count(t, `SELECT COUNT(*) FROM runners`)
	powerless := func(s *sess, pw string) {
		t.Helper()
		if out := string(s.want(t, "POST", ownerPath+"/password", map[string]any{"password": pw}, 403)); !strings.Contains(out, "err.users.owner_first_password") {
			t.Fatalf("первый пароль владельца: %s", out)
		}
		if code, _ := s.do(t, "POST", "/api/v1/account/password", map[string]any{"current": usersToken, "password": pw}); code < 400 {
			t.Fatalf("свой пароль по токену: %d", code)
		}
		if x, _ := loginAs(t, e.srv, "owner", pw); x != nil {
			t.Fatal("пароль из входа по токену подошёл")
		}
		s.want(t, "PUT", launchPath, map[string]any{"enabled": true, "limit": 9}, 403)
		s.want(t, "POST", "/api/v1/projects/infra/runners", map[string]any{"name": "x"}, 403)
		if code, out := e.tryLaunch(t, s); code != 403 {
			t.Fatalf("запуск: %d %s", code, out)
		}
		if e.runs(t) != 0 || e.count(t, `SELECT COUNT(*) FROM runners`) != runners || e.count(t, `SELECT COUNT(*) FROM launch_people`) != 0 {
			t.Fatal("вход по токену дошёл до запуска")
		}
	}
	owner := mustLogin(t, e.srv, "", usersToken)
	powerless(owner, "stolen-owner-pass")
	// Второго владельца не бывает, и сделать владельцем нельзя.
	owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "owner", "password": "stolen-owner-pass", "role": "admin"}, 409)
	owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "owner2", "password": "stolen-owner-pass", "role": "owner"}, 400)
	// Вместо мёртвой формы — команда для машины доски.
	for _, path := range []string{"/settings/users", "/account"} {
		page := string(owner.want(t, "GET", path, nil, 200))
		if !strings.Contains(page, "docker exec -i doska /doska -set-password owner") || strings.Contains(page, "data-account-pw") {
			t.Errorf("%s: нет команды или осталась форма", path)
		}
	}
	owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "eve", "password": "password-of-eve", "role": "admin"}, 201)
	eve := mustLogin(t, e.srv, "eve", "password-of-eve")
	if code, out := e.tryLaunch(t, eve); code != 403 || !strings.Contains(out, "err.runs.owner_password") {
		t.Fatalf("администратор при владельце без пароля: %d %s", code, out)
	}
	for _, c := range [][3]any{{"PUT", launchPath, map[string]any{"enabled": true, "limit": 9}},
		{"POST", "/api/v1/projects/infra/runners", map[string]any{"name": "x"}}} {
		eve.want(t, c[0].(string), c[1].(string), c[2], 403)
	}
	powerless(eve, "stolen-owner-pass")
	if err := e.st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	if code, _ := owner.do(t, "GET", ownerPath+"/tokens", nil); code != 401 {
		t.Fatalf("прежний вход по токену: %d", code)
	}
	if s, _ := loginAs(t, e.srv, "", usersToken); s != nil {
		t.Fatal("после пароля токен открыл вход")
	}
	eve.want(t, "POST", ownerPath+"/password", map[string]any{"password": "stolen-owner-pass"}, 403)
	if code, out := e.tryLaunch(t, eve); code != 403 || !strings.Contains(out, "err.runs.not_allowed") {
		t.Fatalf("тот же администратор после пароля владельца: %d %s", code, out)
	}
	var me service.UserDTO
	json.Unmarshal(eve.want(t, "POST", "/api/v1/users", map[string]any{"username": "mallory", "password": "password-of-mallory", "role": "admin"}, 201), &me)
	e.allow(t, eve, me.ID, true, 403)
	if n := e.runs(t); n != 0 {
		t.Fatalf("запусков %d", n)
	}
	// Другое значение переменной окружения заданный пароль не меняет; в браузере владелец меняет его как прежде.
	if set, err := e.st.SeedOwnerPassword(ctx, "owner-password-env"); set || err != nil {
		t.Fatalf("переменная сменила пароль: %v %v", set, err)
	}
	mustLogin(t, e.srv, "owner", "owner-password-1").want(t, "POST", "/api/v1/account/password", map[string]any{"current": "owner-password-1", "password": "owner-password-2"}, 200)
	mustLogin(t, e.srv, "owner", "owner-password-2")
	// База из копии, где пароля ещё не было: всё сначала, а пароль с машины доски закрывает открытое токеном.
	noPassword()
	again := mustLogin(t, e.srv, "", usersToken)
	powerless(again, "stolen-owner-pass")
	if set, err := e.st.SeedOwnerPassword(ctx, "owner-password-3"); !set || err != nil {
		t.Fatalf("первый пароль из окружения: %v %v", set, err)
	}
	if code, _ := again.do(t, "GET", ownerPath+"/tokens", nil); code != 401 {
		t.Fatalf("вход по токену пережил пароль: %d", code)
	}
}

func TestOwnerChoosesWhoLaunches(t *testing.T) {
	e := newRunsEnv(t, 5)
	mary, bob := e.human(t, "mary", "admin"), e.human(t, "bob", "admin")
	member := e.human(t, "carol", "member")
	s := mustLogin(t, e.srv, "mary", "password-of-mary")
	if page := string(s.want(t, "GET", "/settings/projects/infra", nil, 200)); !strings.Contains(page, "has not allowed you") {
		t.Error("настройки не говорят, чего не хватает")
	}
	e.admin.want(t, "PUT", fmt.Sprintf("/api/v1/launch/people/%d", member), map[string]any{"on": true}, 400)
	e.allow(t, e.admin, mary, true, 200)
	if code, out := e.tryLaunch(t, s); code == 201 {
		t.Fatalf("назначение разрешённого администратора не запустило: %s", out)
	}
	if n := e.runs(t); n != 1 {
		t.Fatalf("запусков %d", n)
	}
	e.allow(t, s, bob, true, 403) // разрешает только владелец
	// Свой пароль разрешения не снимает, чужая рука — снимает.
	s.want(t, "POST", "/api/v1/account/password", map[string]any{"current": "password-of-mary", "password": "password-of-mary-2"}, 200)
	has := func() int { return e.count(t, `SELECT COUNT(*) FROM launch_people`) }
	if has() != 1 {
		t.Fatal("смена своего пароля сняла разрешение")
	}
	b := mustLogin(t, e.srv, "bob", "password-of-bob")
	b.want(t, "POST", fmt.Sprintf("/api/v1/users/%d/password", mary), map[string]any{"password": "password-of-bobs-choice"}, 200)
	if has() != 0 {
		t.Fatal("чужой пароль сохранил разрешение")
	}
	e.allow(t, e.admin, mary, true, 200)
	b.want(t, "POST", fmt.Sprintf("/api/v1/users/%d/identities", mary), map[string]any{"provider": "corp", "subject": "bob@example.com"}, 200)
	if has() != 0 {
		t.Fatal("чужая привязка входа сохранила разрешение")
	}
	// Отключили или сняли роль и вернули — запускать снова разрешает владелец.
	path := fmt.Sprintf("/api/v1/users/%d", mary)
	for _, c := range []struct{ off, on map[string]any }{
		{map[string]any{"disabled": true}, map[string]any{"disabled": false}},
		{map[string]any{"role": "member"}, map[string]any{"role": "admin"}},
	} {
		e.allow(t, e.admin, mary, true, 200)
		b.want(t, "PATCH", path, map[string]any{"name": "Mary"}, 200)
		if has() != 1 {
			t.Fatal("новое имя сняло разрешение")
		}
		b.want(t, "PATCH", path, c.off, 200)
		b.want(t, "PATCH", path, c.on, 200)
		if has() != 0 {
			t.Fatalf("%v сохранило разрешение", c.off)
		}
		if code, out := e.tryLaunch(t, mustLogin(t, e.srv, "mary", "password-of-bobs-choice")); code != 403 || !strings.Contains(out, "err.runs.not_allowed") {
			t.Fatalf("после %v: %d %s", c.on, code, out)
		}
	}
	if on, off := e.count(t, `SELECT COUNT(*) FROM audit WHERE key = 'au.launcher_on'`), e.count(t, `SELECT COUNT(*) FROM audit WHERE key = 'au.launcher_off'`); on != 4 || off != 4 {
		t.Errorf("журнал: разрешено %d, снято %d", on, off)
	}
}

// Сбой чтения базы — не отказ: на 401 программа гасит работающих агентов.
func TestRunnerGateWhenBaseFails(t *testing.T) {
	e := newRunsEnv(t, 1)
	if _, err := e.st.DB.Exec(`ALTER TABLE runners RENAME TO runners_away`); err != nil {
		t.Fatal(err)
	}
	for range 30 { // и попыток входа не тратит
		if code, _, out := e.call(t, e.token, "GET", "/api/v1/runner/runs", nil); code != 503 || !strings.Contains(out, "err.runs.unavailable") {
			t.Fatalf("база не отвечает: %d %s", code, out)
		}
	}
	if _, err := e.st.DB.Exec(`ALTER TABLE runners_away RENAME TO runners`); err != nil {
		t.Fatal(err)
	}
	e.list(t, e.token)
}

func TestRunnerPace(t *testing.T) {
	e := newRunsEnv(t, 1)
	other := e.runner(t, "server")
	for i := range 5000 {
		if code, _, out := e.call(t, e.token, "POST", "/api/v1/runner/runs/99/defer", map[string]any{"reason": "x"}); code == 429 {
			if i < runnerBurst || !strings.Contains(out, "err.runs.too_many") {
				t.Fatalf("запрос %d: %s", i, out)
			}
			e.list(t, other) // у каждой программы своё ведро
			return
		}
	}
	t.Fatal("предела нет")
}

// Пока программы не было, её место заняли: вернувшийся запуск остановлен, программе сказано гасить агента.
func TestLateReturn(t *testing.T) {
	lose := func(t *testing.T, e *runsEnv, agent string) (task, run int64) {
		task, run = e.launched(t, agent)
		e.must(t, run, "claim", map[string]any{"claim": claimA})
		e.advance(200 * time.Second)
		e.list(t, e.token)
		if s := e.state(t, run); s != "lost" {
			t.Fatalf("замолчавший: %s", s)
		}
		return task, run
	}
	refused := func(t *testing.T, e *runsEnv, run int64) {
		t.Helper()
		for range 2 {
			if code, _, out := e.run(t, run, "heartbeat", map[string]any{"claim": claimA, "running": true}); code != 409 || !strings.Contains(out, "err.runs.ended") {
				t.Fatalf("возврат: %d %s", code, out)
			}
		}
		var note string
		e.st.DB.QueryRow(`SELECT note FROM agent_runs WHERE id = ? AND state = 'stopped'`, run).Scan(&note)
		if note != "@late" {
			t.Errorf("причина: %q, состояние %s", note, e.state(t, run))
		}
	}
	t.Run("предел", func(t *testing.T) {
		e := newRunsEnv(t, 1)
		_, run := lose(t, e, "bot-dev-1")
		_, next := e.launched(t, "bot-dev-2")
		e.must(t, next, "claim", map[string]any{"claim": claimB})
		refused(t, e, run)
		if s := e.state(t, next); s != "claimed" {
			t.Errorf("занявший место: %s", s)
		}
	})
	t.Run("имя", func(t *testing.T) {
		e := newRunsEnv(t, 5)
		_, run := lose(t, e, "bot-dev-1")
		var other struct{ Key string }
		json.Unmarshal(e.admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", e.task(t)), nil, 200), &other)
		if code, _, body := e.claim(t, map[string]any{"role": "dev", "name": "bot-dev-1", "card": other.Key}); code != 200 {
			t.Fatal(body)
		}
		refused(t, e, run)
	})
	t.Run("повтор", func(t *testing.T) {
		e := newRunsEnv(t, 5)
		task, run := lose(t, e, "bot-dev-1")
		page := string(e.admin.want(t, "GET", e.page(t, task), nil, 200))
		if !strings.Contains(page, `data-lost="bot-dev-1"`) || !strings.Contains(page, "may still be working") {
			t.Error("карточка не предупреждает, что прежний агент может работать")
		}
		e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/runs/%d/retry", task, run), nil, 201)
		refused(t, e, run)
	})
}

// Запуск назначает карточку агенту обычной правкой: прежний исполнитель остаётся в истории, второго запуска нет.
func TestLaunchAssignsIssue(t *testing.T) {
	e := newRunsEnv(t, 5)
	see := func(id int64) (who, log string) {
		var v struct {
			Assignee string
			Log      []struct{ Text string }
		}
		b := e.admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200)
		json.Unmarshal(b, &v)
		return v.Assignee, string(b)
	}
	id := e.task(t)
	e.assign(t, id, "someone")
	e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/launch", id), map[string]any{"agent": "bot-dev-1"}, 201)
	if who, _ := see(id); who != "bot-dev-1" {
		t.Errorf("исполнитель после запуска: %q", who)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM entries WHERE task_id = ? AND author = ? AND args LIKE '%someone%' AND args LIKE '%bot-dev-1%'`, id, store.Owner()); n != 1 {
		t.Errorf("смена исполнителя в истории: %d", n)
	}
	if n := e.runs(t); n != 1 {
		t.Fatalf("запусков %d", n)
	}
	// Запуск по роли: имя появляется при взятии, тогда же и назначение.
	id = e.task(t)
	e.assign(t, id, "someone")
	var d service.RunDTO
	json.Unmarshal(e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/launch", id), map[string]any{"role": "dev"}, 201), &d)
	if who, _ := see(id); who != "someone" {
		t.Errorf("исполнитель до взятия: %q", who)
	}
	got := e.must(t, d.ID, "claim", map[string]any{"claim": claimA})
	if who, _ := see(id); who == "" || who != got.Agent {
		t.Errorf("исполнитель после взятия: %q, агент %q", who, got.Agent)
	}
	if n := e.runs(t); n != 2 {
		t.Fatalf("запусков %d", n)
	}
}

// restoredCheck — что должно быть после старта на базе из копии.
func restoredCheck(t *testing.T, e *runsEnv, ids ...int64) {
	t.Helper()
	restored, err := e.svc.Runs().Settle(context.Background())
	if err != nil || !restored {
		t.Fatalf("восстановление не замечено: %v %v", restored, err)
	}
	for _, id := range ids {
		var note string
		e.st.DB.QueryRow(`SELECT note FROM agent_runs WHERE id = ? AND state = 'stopped'`, id).Scan(&note)
		if note != "@restored" {
			t.Errorf("запуск %d: %s, причина %q", id, e.state(t, id), note)
		}
	}
	if n := e.count(t, `SELECT COUNT(*) FROM runners WHERE revoked_at IS NULL`) + e.count(t, `SELECT COUNT(*) FROM launch_people`); n != 0 {
		t.Errorf("действующих программ и разрешений: %d", n)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM audit WHERE key = 'au.launch_restored'`); n != 1 {
		t.Errorf("в журнале: %d", n)
	}
	if again, err := e.svc.Runs().Settle(context.Background()); err != nil || again {
		t.Errorf("второй старт: %v %v", again, err)
	}
}

func TestRestoredBoardLaunchesNothing(t *testing.T) {
	e := newRunsEnv(t, 5)
	ctx := context.Background()
	for i := range 2 { // первый старт и обычный перезапуск
		if restored, err := e.svc.Runs().Settle(ctx); err != nil || restored {
			t.Fatalf("старт %d: %v %v", i, restored, err)
		}
	}
	e.allow(t, e.admin, e.human(t, "mary", "admin"), true, 200)
	_, queued := e.launched(t, "bot-dev-1")
	_, taken := e.launched(t, "bot-dev-2")
	e.must(t, taken, "claim", map[string]any{"claim": claimA})
	old := e.runner(t, "revoked later")
	if err := e.svc.Runs().MarkRestored(ctx); err != nil {
		t.Fatal(err)
	}
	restoredCheck(t, e, queued, taken)
	for _, tok := range []string{e.token, old} {
		if code, _, _ := e.call(t, tok, "GET", "/api/v1/runner/runs", nil); code != 401 {
			t.Errorf("прежний токен: %d", code)
		}
	}
	if page := string(e.admin.want(t, "GET", "/settings/projects/infra", nil, 200)); !strings.Contains(page, "restored from a backup") {
		t.Error("настройки не говорят о восстановлении")
	}
	if code, _, body := e.claim(t, map[string]any{"role": "dev", "name": "bot-dev-2"}); code != 200 {
		t.Errorf("имя остановленного запуска: %d %s", code, body)
	}
	e.runner(t, "again")
	if page := string(e.admin.want(t, "GET", "/settings/projects/infra", nil, 200)); strings.Contains(page, "restored from a backup") {
		t.Error("программу подключили, а предупреждение осталось")
	}
}

func TestSettingsListSignature(t *testing.T) {
	e := newRunsEnv(t, 1)
	if _, err := e.st.DB.Exec(`DELETE FROM runner_projects`); err != nil { // программа без проектов — тоже строка списка
		t.Fatal(err)
	}
	if out := string(e.admin.want(t, "GET", launchPath, nil, 200)); strings.Contains(out, `"projects":null`) {
		t.Error(out)
	}
	var v service.LaunchSettingsDTO
	json.Unmarshal(e.admin.want(t, "GET", launchPath, nil, 200), &v)
	if page := string(e.admin.want(t, "GET", "/settings/projects/infra", nil, 200)); v.Seen() == "" || !strings.Contains(page, `data-seen="`+v.Seen()+`"`) {
		t.Errorf("подпись списка программ: %q", v.Seen())
	}
}
