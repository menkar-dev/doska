package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// `taskboard -migrate` обязан доходить до своей ветки: раньше flag.Parse() отвергал незнакомый флаг
// раньше, чем main смотрел os.Args, и шаг миграций выката не работал (DOSKA-128). Без URL ветка
// отвечает своей ошибкой — по ней и узнаём, что флаг разобран.
func TestMigrateFlagIsParsed(t *testing.T) {
	if os.Getenv("TASKBOARD_TEST_MIGRATE_CHILD") == "1" {
		os.Args = []string{"taskboard", "-migrate"}
		main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMigrateFlagIsParsed$")
	cmd.Env = append(os.Environ(), "TASKBOARD_TEST_MIGRATE_CHILD=1", "TASKBOARD_TOKEN=test-token-0123456789", "LISTEN_ADDR=127.0.0.1:0",
		"MIGRATE_DATABASE_URL=", "DATABASE_URL=")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("ожидался выход с ошибкой: нет URL; вывод: %s", out)
	}
	if strings.Contains(string(out), "not defined") || !strings.Contains(string(out), "-migrate: задайте") {
		t.Fatalf("флаг -migrate не разобран: %s", out)
	}
}
