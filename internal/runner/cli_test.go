package runner

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

func TestBoardURL(t *testing.T) {
	for in, want := range map[string]string{
		"board.example.com":              "https://board.example.com",
		" https://board.example.com/mcp": "https://board.example.com",
		"https://example.com/doska/":     "https://example.com/doska",
		"localhost:8095":                 "http://localhost:8095",
		"http://127.0.0.1:8095":          "http://127.0.0.1:8095",
		"http://[::1]:8095":              "http://[::1]:8095",
	} {
		if got, err := BoardURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "http://board.example.com", "http://192.0.2.7:8095", "http://localhost.example.com",
		"http://127.0.0.1.example.com", "ftp://board.example.com", "https://user:pass@board.example.com", "https://"} {
		if got, err := BoardURL(in); err == nil {
			t.Errorf("%q принят: %q", in, got)
		}
	}
}

func TestSettingsAreStrict(t *testing.T) {
	t.Setenv(HomeEnv, t.TempDir())
	h, err := OpenHome()
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := json.Marshal(t.TempDir())
	good := fmt.Sprintf(`{"max_agents": 2, "projects": {"demo": {"repo": %s}}, "roles": {"dev": {"command": ["agent", "{issue}"]}}}`, abs)
	for raw, want := range map[string]string{
		good:                     "",
		"\ufeff" + good:          "",
		`{"max_agent": 2}`:       "unknown field",
		`{"max_agents": 0}`:      "max_agents",
		`{"timeout_minutes": 0}`: "timeout_minutes",
		`{} {}`:                  "after the end",
		`{"projects": {"demo": {"repo": "work/demo"}}}`:                         "full path",
		`{"roles": {"dev": {"command": []}}}`:                                   "empty",
		`{"roles": {"dev": {"command": ["run-{issue}"]}}}`:                      "cannot depend",
		fmt.Sprintf(`{"projects": {"demo": {"repo": %s, "base": "--x"}}}`, abs): "wrong base",
	} {
		os.WriteFile(h.settings(), []byte(raw), 0o600)
		s, err := h.loadSettings()
		if want == "" {
			if err != nil || s.MaxAgents != 2 || s.Timeout != 120 {
				t.Errorf("%s: %+v %v", raw, s, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestBatchFilesAreRefused(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "agent.cmd")
	os.WriteFile(name, []byte("@echo off\n"), 0o700)
	if _, err := program(name); err == nil || !strings.Contains(err.Error(), "batch file") {
		t.Fatalf("%v", err)
	}
}

// after — значения флага до следующего.
func after(cmd []string, flag string) []string {
	i := slices.Index(cmd, flag)
	if i < 0 {
		return nil
	}
	rest := cmd[i+1:]
	if j := slices.IndexFunc(rest, func(a string) bool { return strings.HasPrefix(a, "--") }); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

func TestSampleSettings(t *testing.T) {
	h := Home{Dir: t.TempDir()}
	s := defaultSettings(h)
	if err := s.valid(); err != nil {
		t.Fatal(err)
	}
	plain, tests := s.Roles[anyRole].Command, sampleRole(h, []string{"go test ./...", "flutter test"}).Command
	if got := after(plain, "--tools"); !slices.Equal(got, []string{"Read,Edit,Write,Glob,Grep"}) {
		t.Errorf("в образце лишние инструменты: %s", got)
	}
	if got := after(plain, "--allowedTools"); !slices.Equal(got, []string{"mcp__doska", "Edit(./**)"}) {
		t.Errorf("образец даёт лишнее: %s", got)
	}
	if got := after(tests, "--allowedTools"); !slices.Equal(got, []string{"mcp__doska", "Edit(./**)", "Bash(go test ./...)", "Bash(flutter test)"}) {
		t.Errorf("команда с тестами даёт лишнее: %s", got)
	}
	for _, cmd := range [][]string{plain, tests} {
		// acceptEdits разрешил бы оболочке sed, cp и rm.
		if !slices.Equal(after(cmd, "--permission-mode"), []string{"dontAsk"}) || !slices.Equal(after(cmd, "--permission-prompts"), []string{"none"}) {
			t.Errorf("режим разрешений: %s", cmd)
		}
		for _, want := range []string{"--restricted", "--strict-mcp-config"} {
			if !slices.Contains(cmd, want) {
				t.Errorf("в образце нет %s", want)
			}
		}
	}
}

func TestAddWithTests(t *testing.T) {
	b := newBench(t)
	for _, bad := range []string{"go test *", "go test; ls", "go test && ls", "go test $(ls)", "go test > x", "go test `ls`", "go test\nls", "", " ls", `go test "x"`, "a (b)"} {
		if code, out := session(t, "", "add", "-test", bad, "demo", b.repo); code != exitError {
			t.Errorf("%q принято: %s", bad, out)
		}
	}
	os.Remove(b.h.settings())
	code, out := session(t, "", "add", "-test", "go test ./...", "-test", "./gradlew :app:test --offline", "demo", b.repo)
	if code != exitOK || !strings.Contains(out, "run anything on this computer") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out = session(t, "", "add", "other", b.repo); code != exitOK {
		t.Fatal(out)
	}
	s, err := b.h.loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	demo, other := s.Projects["demo"], s.Projects["other"]
	if r, _ := s.role(demo, "dev"); !slices.Contains(r.Command, "Bash(./gradlew :app:test --offline)") || !demo.AgentGit {
		t.Errorf("%+v", demo)
	}
	if r, _ := s.role(other, "dev"); strings.Contains(strings.Join(r.Command, " "), "Bash") || other.AgentGit {
		t.Errorf("тесты одного проекта открыты в другом: %s", r.Command)
	}

	// Повтор без ключей оставляет оболочку, но не молча; -no-test её убирает.
	const both = "run: go test ./..., ./gradlew :app:test --offline\n"
	if code, out = session(t, "", "add", "demo", b.repo); code != exitOK || !strings.Contains(out, both) || !strings.Contains(out, "-no-test demo") {
		t.Errorf("%d %s", code, out)
	}
	if _, err = b.h.saveCredential(Credential{Board: b.s.srv.URL, Token: testToken}, true); err != nil {
		t.Fatal(err)
	}
	if _, out = session(t, "", "status"); !strings.Contains(out, both) {
		t.Errorf("%s", out)
	}
	if code, out = session(t, "", "add", "-no-test", "-test", "go test", "demo", b.repo); code != exitError {
		t.Errorf("%d %s", code, out)
	}
	if code, out = session(t, "", "add", "-no-test", "demo", b.repo); code != exitOK || strings.Contains(out, "run") {
		t.Errorf("%d %s", code, out)
	}
	if s, err = b.h.loadSettings(); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.role(s.Projects["demo"], "dev"); strings.Contains(strings.Join(r.Command, " "), "Bash") || s.Projects["demo"].AgentGit {
		t.Errorf("оболочка осталась: %+v", s.Projects["demo"])
	}
}

func TestClaudeVersion(t *testing.T) {
	for out, ok := range map[string]bool{"2.1.325 (Claude Code)\n": true, "2.2.0": true, "3.0.1": true, "2.1.99 (Claude Code)": false, "1.9.400": false, "": false} {
		if err := claudeVersion(out); (err == nil) != ok {
			t.Errorf("%q: %v", out, err)
		}
	}
}

func TestLogRotation(t *testing.T) {
	name := filepath.Join(t.TempDir(), "runner.log")
	r, err := openLog(name)
	if err != nil {
		t.Fatal(err)
	}
	r.max = 100
	for i := range 50 {
		fmt.Fprintf(r, "line %02d %s\n", i, strings.Repeat("x", 20))
	}
	r.Close()
	files, _ := filepath.Glob(name + "*")
	if len(files) != logFiles {
		t.Fatalf("%q", files)
	}
	for _, f := range files {
		if fi, _ := os.Stat(f); fi.Size() > 100 {
			t.Errorf("%s: %d байт", f, fi.Size())
		}
	}
	if b, _ := tail(name, 1); !strings.HasPrefix(string(b), "line 49") {
		t.Errorf("%q", b)
	}
}

// session прогоняет команду с ответами человека.
func session(t *testing.T, input string, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	c := &cli{in: bufio.NewReader(strings.NewReader(input)), out: &out, err: &out}
	c.secret = c.line
	code := c.main(args)
	return code, out.String()
}

func TestLoginStatusAndMove(t *testing.T) {
	b := newBench(t)
	secret := testToken[len("dsr_abc123_"):]
	clean := func(out string) {
		t.Helper()
		if strings.Contains(out, secret) {
			t.Errorf("токен на экране: %s", out)
		}
	}
	code, out := session(t, b.s.srv.URL+"\ndsr_wrong_token\n", "login", "-file")
	if code != exitError || !strings.Contains(out, "nothing is saved") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out = session(t, "http://board.example.com\n"+testToken+"\n", "login", "-file"); code != exitError || !strings.Contains(out, "plain http") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out = session(t, "", "login", testToken); code != exitError {
		t.Fatalf("токен принят аргументом: %s", out)
	}
	clean(out)
	if code, out = session(t, b.s.srv.URL+"/mcp\n"+testToken+"\n", "login", "-file"); code != exitOK {
		t.Fatalf("%d %s", code, out)
	}
	clean(out)
	c, kind, err := b.h.credential()
	if err != nil || kind != sys.StoreFile || c.Board != b.s.srv.URL || c.Token != testToken {
		t.Fatalf("%v %s %v", c, kind, err)
	}
	if s := fmt.Sprintf("%v %+v %s", c, c, &c); strings.Contains(s, secret) {
		t.Errorf("токен печатается: %s", s)
	}
	b.settings(func(s *Settings) { s.Roles = map[string]Role{"dev": fake("report", b.h.mcp())} })
	if code, out = session(t, "", "status"); code != exitError || !strings.Contains(out, "Agents:   no token") {
		t.Errorf("%d %s", code, out)
	}
	for token, want := range map[string]string{"dsk_bad": "not saved", testToken: "runner token", "dsk good": "not a token"} {
		if code, out = session(t, b.s.srv.URL+"\n\n"+token+"\n", "login", "-file"); code != exitError || !strings.Contains(out, want) {
			t.Errorf("%s: %d %s", want, code, out)
		}
	}
	if code, out = session(t, b.s.srv.URL+"\n\ndsk_good\n", "login", "-file"); code != exitOK || strings.Contains(out, "dsk_good") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out = session(t, "", "status"); code != exitOK || !strings.Contains(out, "accepts the token") || !strings.Contains(out, "not running") {
		t.Errorf("%d %s", code, out)
	}
	clean(out)
	// Переезд доски: новый адрес, токен прежний.
	moved := newStub(t)
	if code, out = session(t, moved.srv.URL+"\n\n", "login", "-file"); code != exitOK {
		t.Fatalf("%d %s", code, out)
	}
	if c, _, _ = b.h.credential(); c.Board != moved.srv.URL || c.Token != testToken {
		t.Errorf("%v", c)
	}
	if raw, _ := os.ReadFile(b.h.mcp()); !strings.Contains(string(raw), moved.srv.URL+"/mcp") || !strings.Contains(string(raw), "Bearer dsk_good") {
		t.Errorf("подключение агентов не переехало: %s", raw)
	}
	if code, out = session(t, "", "logout"); code != exitOK {
		t.Fatal(out)
	}
	if _, err = os.Stat(b.h.mcp()); err == nil {
		t.Error("токен агентов остался")
	}
	if _, _, err = b.h.credential(); err == nil {
		t.Error("секрет остался")
	}
}

func TestInitAndAdd(t *testing.T) {
	b := newBench(t)
	os.Remove(b.h.settings())
	if code, out := session(t, "", "add", "demo", t.TempDir()); code != exitError || !strings.Contains(out, "not a git repository") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := session(t, "", "add", "-base", "main", "demo", b.repo); code != exitOK {
		t.Fatal(out)
	}
	s, err := b.h.loadSettings()
	if err != nil || s.Projects["demo"].Base != "main" || !slices.Contains(s.Roles[anyRole].Command, "dontAsk") {
		t.Fatalf("%+v %v", s, err)
	}
	if raw, _ := os.ReadFile(b.h.settings()); bytes.Contains(raw, []byte(`\u00`)) {
		t.Error("файл для человека записан кодами")
	}
}

// Команда run целиком: вход, замок, status и stop.
func TestRunCommand(t *testing.T) {
	b := newBench(t)
	if _, err := b.h.saveCredential(Credential{Board: b.s.srv.URL, Token: testToken}, true); err != nil {
		t.Fatal(err)
	}
	b.settings(func(s *Settings) { s.Roles = map[string]Role{"dev": fake("report")} })
	done := make(chan string)
	go func() {
		code, out := session(t, "", "run")
		done <- fmt.Sprint(code, out)
	}()
	b.s.waitState(b.s.add(1, "TSK-1", "dev", "a"), outDone)
	if code, out := session(t, "", "run"); code != exitLocked {
		t.Errorf("вторая программа: %d %s", code, out)
	}
	if _, out := session(t, "", "status"); !strings.Contains(out, "running, process") || !strings.Contains(out, "connected") {
		t.Error(out)
	}
	if code, out := session(t, "", "stop"); code != exitOK {
		t.Error(out)
	}
	if out := <-done; !strings.HasPrefix(out, "0") {
		t.Error(out)
	}
	if code, out := session(t, "", "logs"); code != exitOK || !strings.Contains(out, "agent started") || strings.Contains(out, testToken) {
		t.Errorf("%d %s", code, out)
	}
	if code, out := session(t, "", "logs", "TSK-1"); code != exitOK {
		t.Error(out)
	}
	if code, out := session(t, "", "install"); code != exitError || !strings.Contains(out, HomeEnv) {
		t.Errorf("%d %s", code, out)
	}
}
