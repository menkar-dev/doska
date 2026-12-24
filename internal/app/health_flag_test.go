package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// -health берёт секрет из файла работающего сервиса, а заданный в окружении — в первую очередь.
func TestHealthSecretSources(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Health-Secret")
		w.Write([]byte("ok\n"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	path := healthSecretPath(filepath.Join(dir, "board.db"))
	if err := os.WriteFile(path, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	secret := newHealthSecret()
	if len(secret) < 16 {
		t.Fatalf("секрет короткий: %d", len(secret))
	}
	if err := writeSecret(path, secret); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LISTEN_ADDR", srv.Listener.Addr().String())
	t.Setenv("DB_PATH", filepath.Join(dir, "board.db"))
	t.Setenv(healthSecretEnv, "")
	if code := runHealth(); code != 0 || got != secret {
		t.Fatalf("из файла: код %d, секрет совпал: %v", code, got == secret)
	}
	t.Setenv(healthSecretEnv, "secret-from-environment")
	if code := runHealth(); code != 0 || got != "secret-from-environment" {
		t.Fatalf("из окружения: код %d, %q", code, got)
	}
}
