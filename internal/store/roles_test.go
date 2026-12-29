package store

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Копия живой базы — только по DOSKA_LIVE_DB_COPY.

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

func checkLegacyAgrees(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	us, err := s.UserRepo().Users(ctx)
	Must(t, err)
	for _, u := range us {
		if u.Kind == issue.KindAgent {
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
		Must(t, issue.SetProjectMember(ctx, units, issue.ProjectMember{Project: project, SubjectKind: kind, Subject: subject, Role: role}, nil, ""))
		checkLegacyAgrees(t, s)
	}

	Must(t, s.SetMember(ctx, "alfa", eve, RoleEditor))
	checkLegacyAgrees(t, s)
	ms, err := s.PermissionRepo().ProjectMembers(ctx, "alfa")
	Must(t, err)
	got := map[string]string{}
	for _, m := range ms {
		got[m.Subject] = m.Role
	}
	if len(ms) != 2 || got[itoa64(eve)] != issue.RoleKeyDeveloper {
		t.Fatalf("прежний путь не записал роль: %v", got)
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
	member("alfa", issue.SubjectUser, itoa64(vic), "ghost")
	sc, err := issue.CreateScheme(ctx, units, "Read only", map[string][]string{issue.PermBrowse: {issue.RoleKeyDeveloper}})
	Must(t, err)
	Must(t, issue.SetProjectScheme(ctx, units, "bravo", sc.ID, nil, ""))
	checkLegacyAgrees(t, s)
	_, err = issue.UpdateGroup(ctx, units, "qa", issue.GroupPatch{Members: &[]int64{vic}})
	Must(t, err)
	checkLegacyAgrees(t, s)
	if old, _ := s.UserRepo().Memberships(ctx, eve); len(old) != 0 {
		t.Fatalf("eve без участия осталась в прежней таблице: %v", old)
	}

	Must(t, issue.SetProjectScheme(ctx, units, "bravo", 0, nil, ""))
	member("bravo", issue.SubjectUser, itoa64(vic), issue.RoleKeyViewer)
	if old, _ := s.UserRepo().Memberships(ctx, vic); old["bravo"] != RoleEditor {
		t.Fatalf("vic сам Viewer и через группу Developer: %q", old["bravo"])
	}
	member("bravo", issue.SubjectUser, itoa64(vic), "")
	_, err = issue.CreateGroup(ctx, units, "readers", "Readers", []int64{vic, eve})
	Must(t, err)
	member("bravo", issue.SubjectGroup, "readers", issue.RoleKeyViewer)
	old, err := s.UserRepo().Memberships(ctx, vic)
	Must(t, err)
	if old["bravo"] != RoleEditor {
		t.Fatalf("vic через две группы (Developer и Viewer): %q", old["bravo"])
	}
	if old, _ := s.UserRepo().Memberships(ctx, eve); old["bravo"] != RoleViewer {
		t.Fatalf("eve через группу Viewer: %q", old["bravo"])
	}

	// Строка роли у владельца осталась от прежних версий: теперь роль владельца не меняется.
	owner, found, err := s.UserRepo().OwnerRow(ctx)
	Must(t, err)
	if found {
		MustExec(t, s.DB, `UPDATE users SET role = 'member' WHERE kind = 'owner'`)
		Must(t, s.SetMember(ctx, "alfa", owner.ID, RoleViewer))
		checkLegacyAgrees(t, s)
		if old, _ := s.UserRepo().Memberships(ctx, owner.ID); old["alfa"] != RoleViewer {
			t.Fatalf("владелец-участник без строки в прежней таблице: %v", old)
		}
	} else {
		t.Error("в базе нет владельца")
	}

	// На них стоит перенос прежних участников.
	for _, k := range issue.BuiltinRoles {
		if err := issue.DeleteRole(ctx, units, k); !errors.Is(err, i18n.ErrConflict) {
			t.Errorf("удаление роли посева %s: %v", k, err)
		}
	}
}

// Строка member у владельца могла остаться от прежних версий; отключённый — никто.
func TestAdminPredicateAgrees(t *testing.T) {
	defer FastPasswords()()
	s, err := OpenMem(t, 0)
	Must(t, err)
	ctx := context.Background()
	human, err := s.CreateUser(ctx, UserInput{Username: "ada", Password: "pass-word-123"})
	Must(t, err)
	agent, err := s.EnsureAgent(ctx, "bot-probe")
	Must(t, err)
	owner, err := issue.LoadOwner(ctx, s.UserRepo())
	Must(t, err)
	for _, c := range []struct {
		id       int64
		role     string
		disabled bool
		want     bool
	}{
		{owner.ID, issue.RoleAdmin, false, true}, {owner.ID, issue.RoleMember, false, true}, {owner.ID, issue.RoleMember, true, false},
		{human.ID, issue.RoleAdmin, false, true}, {human.ID, issue.RoleMember, false, false}, {human.ID, issue.RoleAdmin, true, false},
		{agent.ID, issue.RoleAdmin, false, true}, {agent.ID, issue.RoleMember, false, false},
	} {
		var off any
		if c.disabled {
			off = "2026-01-01T00:00:00Z"
		}
		_, err := s.DB.Exec(`UPDATE users SET role = ?, disabled_at = ? WHERE id = ?`, c.role, off, c.id)
		Must(t, err)
		u, _, err := s.UserRepo().UserByID(ctx, c.id)
		Must(t, err)
		p, err := issue.PrincipalFor(ctx, s.PermissionRepo(), u)
		Must(t, err)
		viewer := false
		for _, v := range issue.ProjectViewers([]*issue.User{u}, nil, nil, nil) {
			viewer = viewer || v.Admin
		}
		if p.Admin != c.want || p.Rights.Admin() != c.want || viewer != c.want {
			t.Errorf("%s, роль %s, отключён %v: принципал %v, решатель %v, «кто видит» %v, ждали %v", u.Kind, c.role, c.disabled, p.Admin, p.Rights.Admin(), viewer, c.want)
		}
	}
}
