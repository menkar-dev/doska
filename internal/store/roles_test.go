package store

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Миграция №35: роли, группы и схемы прав. Данные выдуманные; копия живой базы — только по DOSKA_LIVE_DB_COPY.

// todayCan — что пользователь может сегодня: администратор и владелец — всё, агент (общий токен) — работу
// разработчика везде, человек — по прежней роли участника (редактор пишет, читатель видит), отключённый — ничего.
// delete, manage_sprints и administer действующими проверками не выражаются: спринты сегодня правит только
// администратор (service/sprint.go), удаления задач нет — отсюда false всем, кроме администратора и владельца.
func todayCan(u *issue.User, p *issue.Principal, perm, project string) bool {
	work := slices.Contains([]string{issue.PermCreate, issue.PermEdit, issue.PermTransition, issue.PermComment}, perm)
	switch {
	case u.Disabled:
		return false
	case p.Admin || u.Kind == issue.KindOwner:
		return true
	case u.Kind == issue.KindAgent:
		return perm == issue.PermBrowse || work
	case perm == issue.PermBrowse:
		return p.CanSee(project)
	case work:
		return p.CanWrite(project)
	}
	return false
}

// checkTodaysAbilities — решатель после миграции даёт каждому пользователю ровно сегодняшние права в каждом проекте.
func checkTodaysAbilities(t *testing.T, s *Store) (users, projects int) {
	t.Helper()
	ctx := context.Background()
	us, err := s.UserRepo().Users(ctx)
	Must(t, err)
	var keys []string
	rows, err := s.DB.Query(`SELECT key FROM projects ORDER BY key`)
	Must(t, err)
	for rows.Next() {
		var k string
		Must(t, rows.Scan(&k))
		keys = append(keys, k)
	}
	rows.Close()
	for _, u := range us {
		p, err := issue.PrincipalFor(ctx, s.UserRepo(), u)
		Must(t, err)
		f, found, err := s.PermissionRepo().RightsFacts(ctx, u.ID)
		Must(t, err)
		if !found {
			t.Fatalf("нет фактов прав у %s", u.Author)
		}
		r := issue.ComputeRights(f)
		for _, k := range keys {
			for _, perm := range issue.Permissions {
				if got, want := r.Can(perm, k), todayCan(u, p, perm, k); got != want {
					t.Errorf("%s (%s) в %s, %s: решатель %v, сегодня %v", u.Author, u.Kind, k, perm, got, want)
				}
			}
		}
	}
	return len(us), len(keys)
}

// wipeRoles — база как до №35: таблиц прав нет в данных, схема у проектов не назначена.
func wipeRoles(t *testing.T, s *Store) {
	t.Helper()
	for _, q := range []string{`DELETE FROM project_role_members`, `DELETE FROM group_members`, `DELETE FROM user_groups`,
		`DELETE FROM scheme_grants`, `UPDATE projects SET permission_scheme = NULL`, `DELETE FROM permission_schemes`,
		`DELETE FROM roles`, `PRAGMA user_version = 34`} {
		MustExec(t, s.DB, q)
	}
}

func TestMigration35KeepsTodaysAbilities(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite и файл базы")
	defer FastPasswords()()
	dir := t.TempDir()
	path := filepath.Join(dir, "b.db")
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	Must(t, err)
	ctx := context.Background()
	for _, k := range []string{"alfa", "bravo", "charlie"} {
		_, err := s.CreateProject(ctx, ProjectInput{Key: k, Name: &k})
		Must(t, err)
	}
	mk := func(name, role string) int64 {
		u, err := s.CreateUser(ctx, UserInput{Username: name, Name: name, Password: "pass-word-123", Role: role})
		Must(t, err)
		return u.ID
	}
	mk("ada", roleAdmin)
	eve, vic, dan := mk("eve", roleMember), mk("vic", roleMember), mk("dan", roleMember)
	Must(t, s.SetMember(ctx, "alfa", eve, RoleEditor))
	Must(t, s.SetMember(ctx, "alfa", vic, RoleViewer))
	Must(t, s.SetMember(ctx, "bravo", vic, RoleEditor))
	Must(t, s.SetMember(ctx, "alfa", dan, RoleEditor))
	disabled := true
	_, err = s.UpdateUser(ctx, dan, UserPatch{Disabled: &disabled})
	Must(t, err)
	_, err = issue.EnsureAgent(ctx, s.UserUnits(), s.UserRepo(), "bot-kilo")
	Must(t, err)
	wipeRoles(t, s)
	before := legacyRows(t, s)
	Must(t, s.Close())

	s, err = OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	Must(t, err)
	defer s.Close()
	if after := legacyRows(t, s); !slices.Equal(before, after) {
		t.Fatalf("миграция изменила project_members:\nбыло  %v\nстало %v", before, after)
	}
	checkLegacyAgrees(t, s)
	if n, _ := checkTodaysAbilities(t, s); n != 6 {
		t.Fatalf("пользователей %d, ждали 6 (владелец, четыре человека, агент)", n)
	}
	schemes, err := s.PermissionRepo().Schemes(ctx)
	Must(t, err)
	if len(schemes) != 1 || !schemes[0].Default {
		t.Fatalf("схемы после посева: %+v", schemes)
	}
	g := schemes[0].Grants
	if !slices.Equal(g[issue.PermBrowse], []string{"administrator", "developer", "viewer"}) ||
		!slices.Equal(g[issue.PermComment], []string{"administrator", "developer"}) ||
		!slices.Equal(g[issue.PermAdminister], []string{"administrator"}) {
		t.Fatalf("выдача схемы по умолчанию: %v", g)
	}
	var unset int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM projects WHERE permission_scheme IS NULL`).Scan(&unset))
	if unset != 0 {
		t.Fatalf("проектов без схемы: %d", unset)
	}

	// Повторный накат не возвращает снятого администратором участника.
	MustExec(t, s.DB, `DELETE FROM project_role_members WHERE subject = ?`, itoa64(eve))
	MustExec(t, s.DB, `PRAGMA user_version = 34`)
	Must(t, s.Close())
	s, err = OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	Must(t, err)
	defer s.Close()
	var n int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM project_role_members WHERE subject = ?`, itoa64(eve)).Scan(&n))
	if n != 0 {
		t.Fatalf("повторный накат вернул участника: %d", n)
	}
}

// Копия живой базы (файл SQLite любой версии схемы): после миграции у каждого — сегодняшние права. Сама копия
// в репозиторий не попадает: путь задаётся DOSKA_LIVE_DB_COPY, файл копируется во временный каталог.
func TestMigration35OnLiveCopy(t *testing.T) {
	src := os.Getenv("DOSKA_LIVE_DB_COPY")
	if src == "" {
		t.Skip("DOSKA_LIVE_DB_COPY не задан")
	}
	SkipPG(t, "файл SQLite")
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")
	in, err := os.Open(src)
	Must(t, err)
	out, err := os.Create(path)
	Must(t, err)
	_, err = io.Copy(out, in)
	in.Close()
	Must(t, err)
	Must(t, out.Close())
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	Must(t, err)
	defer s.Close()
	users, projects := checkTodaysAbilities(t, s)
	t.Logf("сверено: пользователей %d, проектов %d", users, projects)
}

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

// checkLegacyAgrees — прежняя project_members совпадает с тем, что выводится из project_role_members: правка
// роли — editor, только просмотр — viewer, иначе строки нет (глобальный admin здесь не в счёт). Только люди.
func checkLegacyAgrees(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	us, err := s.UserRepo().Users(ctx)
	Must(t, err)
	for _, u := range us {
		if u.Kind != issue.KindHuman {
			continue
		}
		old, err := s.UserRepo().Memberships(ctx, u.ID)
		Must(t, err)
		f, _, err := s.PermissionRepo().RightsFacts(ctx, u.ID)
		Must(t, err)
		f.Admin, f.Disabled = false, false
		r := issue.ComputeRights(f)
		for k := range f.Projects {
			want := ""
			switch {
			case r.Can(issue.PermEdit, k):
				want = issue.RoleEditor
			case r.Can(issue.PermBrowse, k):
				want = issue.RoleViewer
			}
			if old[k] != want {
				t.Errorf("%s в %s: project_members %q, из ролей %q", u.Author, k, old[k], want)
			}
		}
	}
}

// Правка участников обоими путями — прежним (editor|viewer) и новым (роль, группа, схема) — держит таблицы
// согласованными в той же транзакции.
func TestLegacyMembersFollowRoles(t *testing.T) {
	defer FastPasswords()()
	s, err := OpenMem(t, 0)
	Must(t, err)
	ctx := context.Background()
	for _, k := range []string{"alfa", "bravo"} {
		_, err := s.CreateProject(ctx, ProjectInput{Key: k, Name: &k})
		Must(t, err)
	}
	mk := func(name string) int64 {
		u, err := s.CreateUser(ctx, UserInput{Username: name, Name: name, Password: "pass-word-123", Role: roleMember})
		Must(t, err)
		return u.ID
	}
	eve, vic := mk("eve"), mk("vic")
	units := s.PermissionUnits()
	member := func(project, kind, subject, role string) {
		t.Helper()
		Must(t, issue.SetProjectMember(ctx, units, issue.ProjectMember{Project: project, SubjectKind: kind, Subject: subject, Role: role}))
		checkLegacyAgrees(t, s)
	}

	Must(t, s.SetMember(ctx, "alfa", eve, RoleEditor))
	checkLegacyAgrees(t, s)
	ms, err := s.PermissionRepo().ProjectMembers(ctx, "alfa")
	Must(t, err)
	if len(ms) != 1 || ms[0].Role != issue.RoleKeyDeveloper {
		t.Fatalf("прежний путь не записал роль: %+v", ms)
	}
	member("bravo", issue.SubjectUser, itoa64(vic), issue.RoleKeyViewer)
	_, err = issue.CreateGroup(ctx, units, "qa", "QA", []int64{eve})
	Must(t, err)
	member("bravo", issue.SubjectGroup, "qa", issue.RoleKeyDeveloper)
	Must(t, s.SetMember(ctx, "alfa", eve, RoleViewer))
	checkLegacyAgrees(t, s)
	member("alfa", issue.SubjectUser, itoa64(eve), "")
	_, err = issue.CreateRole(ctx, units, "ghost", "Ghost")
	Must(t, err)
	member("alfa", issue.SubjectUser, itoa64(vic), "ghost") // роль без browse — не участник
	sc, err := issue.CreateScheme(ctx, units, "Read only", map[string][]string{issue.PermBrowse: {issue.RoleKeyDeveloper}})
	Must(t, err)
	Must(t, issue.SetProjectScheme(ctx, units, "bravo", sc.ID)) // разработчик в bravo теперь только читает
	checkLegacyAgrees(t, s)
	_, err = issue.UpdateGroup(ctx, units, "qa", issue.GroupPatch{Members: &[]int64{vic}})
	Must(t, err)
	checkLegacyAgrees(t, s)
	if old, _ := s.UserRepo().Memberships(ctx, eve); len(old) != 0 {
		t.Fatalf("eve без участия осталась в прежней таблице: %v", old)
	}

	// Роли посева не удаляются: на них стоит перенос прежних участников.
	for _, k := range issue.BuiltinRoles {
		if err := issue.DeleteRole(ctx, units, k); !errors.Is(err, i18n.ErrConflict) {
			t.Errorf("удаление роли посева %s: %v", k, err)
		}
	}
}

func legacyRows(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.DB.Query(`SELECT project, user_id, role FROM project_members ORDER BY project, user_id`)
	Must(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p, role string
		var id int64
		Must(t, rows.Scan(&p, &id, &role))
		out = append(out, p+"/"+itoa64(id)+"/"+role)
	}
	Must(t, rows.Err())
	return out
}
