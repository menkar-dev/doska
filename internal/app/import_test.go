package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Отказ переноса — код 1 и ни одного обращения к базе: нет URL, оба режима разом, нет файла.
func TestRunImportRefusals(t *testing.T) {
	t.Setenv("MIGRATE_DATABASE_URL", "")
	t.Setenv("DATABASE_URL", "")
	if rc := runImport("x.db", "", false, false); rc != 1 {
		t.Errorf("без URL: код %d", rc)
	}
	t.Setenv("MIGRATE_DATABASE_URL", "postgres://u@127.0.0.1:1/x")
	if rc := runImport("x.db", "y.db", false, false); rc != 1 {
		t.Errorf("оба режима: код %d", rc)
	}
	if rc := runImport(filepath.Join(t.TempDir(), "нет.db"), "", true, false); rc != 1 {
		t.Errorf("нет файла: код %d", rc)
	}
}

// Перенос не поднимает сервис: ему не нужен токен, и до проверок сервера дело не доходит.
func TestImportFlagRunsWithoutToken(t *testing.T) {
	if os.Getenv("TASKBOARD_TEST_IMPORT_CHILD") == "1" {
		os.Args = []string{"doska", "-verify-sqlite", "нет.db"}
		Main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestImportFlagRunsWithoutToken$")
	cmd.Env = append(os.Environ(), "TASKBOARD_TEST_IMPORT_CHILD=1", "TASKBOARD_TOKEN=", "LISTEN_ADDR=:8080",
		"MIGRATE_DATABASE_URL=postgres://u@127.0.0.1:1/x", "DATABASE_URL=")
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
		t.Fatalf("ожидался код 1: %v; вывод: %s", err, out)
	}
	if strings.Contains(string(out), "TASKBOARD_TOKEN") || !strings.Contains(string(out), "cannot be read") {
		t.Fatalf("перенос упёрся не в отсутствие файла: %s", out)
	}
}

// Файл SQLite с меткой переноса: без DATABASE_URL доска на нём не стартует; -back-to-sqlite снимает метку.
func TestMovedSQLiteRefusesToStart(t *testing.T) {
	db := filepath.Join(t.TempDir(), "board.db")
	if os.Getenv("TASKBOARD_TEST_MOVED_CHILD") == "1" {
		os.Args = []string{"doska"}
		Main()
		return
	}
	if err := os.WriteFile(movedMarker(db), []byte("2026-12-22T10:00:00Z\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMovedSQLiteRefusesToStart$")
	cmd.Env = append(os.Environ(), "TASKBOARD_TEST_MOVED_CHILD=1", "TASKBOARD_TOKEN=test-token-0123456789", "LISTEN_ADDR=127.0.0.1:0",
		"DB_PATH="+db, "DATABASE_URL=")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "перенесена в Postgres (2026-12-22T10:00:00Z)") || !strings.Contains(string(out), "-back-to-sqlite") {
		t.Fatalf("доска поднялась на перенесённом файле или отказала не тем: %v; %s", err, out)
	}
	if _, err := os.Stat(db); err == nil {
		t.Fatal("отказ успел создать файл базы")
	}
	if rc := runBackToSQLite(db); rc != 0 {
		t.Fatalf("-back-to-sqlite: код %d", rc)
	}
	if _, moved := movedToPostgres(db); moved {
		t.Fatal("метка осталась")
	}
	if rc := runBackToSQLite(db); rc != 0 {
		t.Fatalf("-back-to-sqlite без метки: код %d", rc)
	}
}
