package store

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestPGRunsUnderAppRole(t *testing.T) {
	raw := PgAdminURL(t)
	tpl, admin, err := PgTemplate(raw)
	if err != nil {
		t.Fatal(err)
	}
	name := PgRandName("tb_t_")
	if _, err := admin.Exec(`CREATE DATABASE ` + name + ` TEMPLATE ` + tpl); err != nil {
		t.Fatal(err)
	}
	// The role is shared by the cluster, so it can log in only during the test.
	const pass = "app-role-test-pass"
	if _, err := admin.Exec(`ALTER ROLE taskboard_app LOGIN PASSWORD '` + pass + `'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`)
		admin.Exec(`ALTER ROLE taskboard_app NOLOGIN PASSWORD NULL`)
	})
	u, _ := url.Parse(PgDBURL(raw, name))
	u.User = url.UserPassword("taskboard_app", pass)
	appURL := u.String()

	s, err := OpenPG(appURL, 0)
	if err != nil {
		t.Fatalf("OpenPG под ролью приложения: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatalf("запись под ролью приложения: %v", err)
	}
	id := Mk(t, s, "под ролью приложения")
	if _, err := s.Comment(ctx, id, "claude-a", "комментарий"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`CREATE TABLE evil (id int)`); err == nil {
		t.Fatal("роль приложения выполнила DDL")
	}
	if _, err := s.DB.Exec(`DROP TABLE tasks CASCADE`); err == nil {
		t.Fatal("роль приложения выполнила DROP")
	}

	empty := PgRandName("tb_e_")
	if _, err := admin.Exec(`CREATE DATABASE ` + empty); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(`DROP DATABASE ` + empty + ` WITH (FORCE)`) })
	u.Path = "/" + empty
	_, err = OpenPG(u.String(), 0)
	if !errors.Is(err, ErrSchemaBehind) || !strings.Contains(err.Error(), "-migrate") {
		t.Fatalf("пустая база: %v", err)
	}
}
