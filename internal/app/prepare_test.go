package app

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepare(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"secrets/owner", "secrets/app", "tools"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "pg-backup.sh"), []byte("echo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pg-second.sh"), []byte("send\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	run := func() (owner, app string) {
		t.Helper()
		if err := prepare(root, func(k string) string { return env[k] }); err != nil {
			t.Fatal(err)
		}
		return read("secrets/owner/password"), read("secrets/app/password")
	}
	owner, app := run()
	if len(owner) < 24 || len(app) < 24 || owner == app {
		t.Fatalf("generated passwords are short or equal: %d, %d", len(owner), len(app))
	}
	if o, a := run(); o != owner || a != app {
		t.Fatal("a second run changed a password")
	}
	env["POSTGRES_PASSWORD"] = `own:er\1`
	if o, a := run(); o != env["POSTGRES_PASSWORD"] || a != app {
		t.Fatal("the environment does not win")
	}
	if got, want := read("secrets/owner/pgpass"), `*:*:*:taskboard_owner:own\:er\\1`+"\n"; got != want {
		t.Fatalf("pgpass %q, want %q", got, want)
	}
	delete(env, "POSTGRES_PASSWORD")
	if o, _ := run(); o != `own:er\1` {
		t.Fatal("removing the variable lost the password in use")
	}
	if read("tools/pg-backup.sh") != "echo\n" || read("tools/pg-second.sh") != "send\n" {
		t.Fatal("the backup script is not copied")
	}
}

func TestWithPassword(t *testing.T) {
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte("p@ss/word\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := withPassword("postgres://app@postgres:5432/board?sslmode=disable", file)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(got)
	if pw, _ := u.User.Password(); err != nil || pw != "p@ss/word" || u.Host != "postgres:5432" || u.RawQuery != "sslmode=disable" {
		t.Fatalf("password not added: %v", err)
	}
	for _, as := range []string{"postgres://app:own@postgres/board", "host=postgres user=app password=x", ""} {
		if got, err := withPassword(as, file); err != nil || got != as {
			t.Fatalf("%q changed to %q (%v)", as, got, err)
		}
	}
	if _, err := withPassword("postgres://app@postgres/board", file+".gone"); err == nil {
		t.Fatal("a missing password file is not reported")
	}
}
