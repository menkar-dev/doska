package sys

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain: бинарь теста служит программой, её агентом и потомком агента.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == GuardCommand {
		os.Exit(Guard(os.Args[2:]))
	}
	if len(os.Args) == 4 && os.Args[1] == "role" {
		out := os.Args[3]
		switch os.Args[2] {
		case "program": // поднимает агента и ждёт, пока её убьют
			t, err := StartTree(exec.Command(os.Args[0], "role", "agent", out), "mark-of-the-test", time.Minute)
			if err != nil {
				panic(err)
			}
			os.WriteFile(out+".pid", []byte(strconv.Itoa(t.Proc.PID)), 0o600)
			time.Sleep(time.Minute)
		case "agent":
			exec.Command(os.Args[0], "role", "tick", out).Start()
			time.Sleep(time.Minute)
		case "tick":
			for i := 0; i < 3000; i++ {
				os.WriteFile(out, []byte(strconv.Itoa(i)), 0o600)
				time.Sleep(20 * time.Millisecond)
			}
		}
		return
	}
	os.Exit(m.Run())
}

func ticking(name string) bool {
	one, _ := os.ReadFile(name)
	time.Sleep(300 * time.Millisecond)
	two, _ := os.ReadFile(name)
	return !bytes.Equal(one, two)
}

func waitTick(t *testing.T, name string) {
	t.Helper()
	for range 1000 {
		if _, err := os.Stat(name); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("потомок не поднялся")
}

// Программу убили: агент с потомками кончается сам — в Windows его держит Job Object, в остальных системах сторож.
func TestTreeAfterTheProgramIsKilled(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tick")
	c := exec.Command(os.Args[0], "role", "program", out)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	waitTick(t, out)
	c.Process.Kill()
	c.Wait()
	for i := 0; ticking(out); i++ {
		if i > 20 {
			t.Fatal("потомок жив")
		}
	}
}

func TestKillLeftSparesOthers(t *testing.T) {
	c := exec.Command(os.Args[0], "role", "tick", filepath.Join(t.TempDir(), "tick"))
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { c.Process.Kill(); c.Wait() }()
	waitTick(t, c.Args[3])
	// Номер процесса достался другой программе: время старта не сходится.
	if KillLeft(Proc{PID: c.Process.Pid, Start: "another"}, "no-such-mark") {
		t.Fatal("закончен чужой процесс")
	}
	if !ticking(c.Args[3]) {
		t.Fatal("чужой процесс не работает")
	}
}

func TestSecretFile(t *testing.T) {
	s := Secrets{Kind: StoreFile, File: filepath.Join(t.TempDir(), "credential")}
	if _, err := s.Load(); !errors.Is(err, ErrNoSecret) {
		t.Fatal(err)
	}
	for _, v := range []string{"one", "two"} {
		if err := s.Save([]byte(v)); err != nil {
			t.Fatal(err)
		}
		if b, err := s.Load(); err != nil || string(b) != v {
			t.Fatalf("%q %v", b, err)
		}
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(s.File); fi.Mode().Perm() != 0o600 {
			t.Errorf("права: %v", fi.Mode())
		}
		os.Chmod(s.File, 0o644)
	} else if out, err := exec.Command("icacls", s.File, "/grant", "*S-1-1-0:R").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	if _, err := s.Load(); err == nil || !strings.Contains(err.Error(), "open to other users") {
		t.Errorf("открытый файл прочитан: %v", err)
	}
	if err := s.Save(make([]byte, SecretMax+1)); err == nil {
		t.Error("слишком длинный секрет сохранён")
	}
}

func TestSecretInTheSystem(t *testing.T) {
	s := Secrets{Kind: StoreSystem, Target: "doska-runner-test-" + strconv.Itoa(os.Getpid())}
	err := s.Save([]byte(`{"a":"b"}`))
	if errors.Is(err, ErrNoStore) && runtime.GOOS != "windows" {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer s.Delete()
	if b, err := s.Load(); err != nil || string(b) != `{"a":"b"}` {
		t.Fatalf("%q %v", b, err)
	}
	if err := s.Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); !errors.Is(err, ErrNoSecret) {
		t.Fatal(err)
	}
	if err := s.Delete(); err != nil {
		t.Fatal(err)
	}
}

func TestLockIsExclusive(t *testing.T) {
	name := filepath.Join(t.TempDir(), "lock")
	f, err := Lock(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(name); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
	f.Close()
	if f, err = Lock(name); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestServiceFiles(t *testing.T) {
	exe, path := `/home/a b/50%/$x/doska-runner`, `/usr/bin:/opt/<x>&"y"`
	u := unitText(exe, path)
	for _, want := range []string{`ExecStart="/home/a b/50%%/$$x/doska-runner" run --background`, `Environment="PATH=/usr/bin:/opt/<x>&\"y\""`} {
		if !strings.Contains(u, want) {
			t.Errorf("нет %s в\n%s", want, u)
		}
	}
	d := xml.NewDecoder(strings.NewReader(plistText(exe, path)))
	var text []string
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if c, ok := tok.(xml.CharData); ok {
			text = append(text, string(c))
		}
	}
	if s := strings.Join(text, "|"); !strings.Contains(s, "|"+exe+"|") || !strings.Contains(s, "|"+path+"|") {
		t.Error(s)
	}
}
