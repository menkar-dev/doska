package service

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Роли, группы и схемы прав на настоящей базе: решатель, запрет удалять занятое, журнал «было → стало», права
// вызывающего и кэш на запрос. Имена выдуманные.
func TestPermissionServiceOnStore(t *testing.T) {
	defer store.FastPasswords()()
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	svc := New(st)
	ps := svc.Permissions()
	for _, k := range []string{"alfa", "bravo"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: k, Name: &k}); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(name string) int64 {
		u, err := svc.Users().Create(ctx, UserInputDTO{Username: name, Name: name, Password: "pass-word-123", Role: issue.RoleMember})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	gil, hal := mk("gil"), mk("hal")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wantErr := func(what string, err, kind error) {
		t.Helper()
		if !errors.Is(err, kind) {
			t.Errorf("%s: %v, ждали %v", what, err, kind)
		}
	}

	_, err = ps.CreateRole(ctx, RoleInputDTO{Key: "tester", Name: "Tester"})
	must(err)
	_, err = ps.RenameRole(ctx, "tester", "QA engineer")
	must(err)
	_, err = ps.CreateGroup(ctx, GroupInputDTO{Key: "qa", Name: "QA", Members: []int64{gil}})
	must(err)
	sc, err := ps.CreateScheme(ctx, SchemeInputDTO{Name: "Strict", Grants: map[string][]string{issue.PermBrowse: {"tester"}}})
	must(err)
	must(ps.SetProjectScheme(ctx, "alfa", ProjectSchemeInputDTO{Scheme: sc.ID}))
	must(ps.SetProjectMember(ctx, "alfa", ProjectMemberInputDTO{SubjectKind: issue.SubjectGroup, Subject: "qa", Role: "tester"}))
	must(ps.SetProjectMember(ctx, "bravo", ProjectMemberInputDTO{SubjectKind: issue.SubjectUser, Subject: strconv.FormatInt(hal, 10), Role: issue.RoleKeyAdministrator}))

	if !ps.Can(ctx, gil, issue.PermBrowse, "alfa") || ps.Can(ctx, gil, issue.PermEdit, "alfa") || ps.Can(ctx, gil, issue.PermBrowse, "bravo") {
		t.Error("права через группу по своей схеме")
	}
	if v := ps.VisibleProjects(ctx, hal); len(v) != 2 || !v["bravo"] || !v[issue.NoProject] {
		t.Errorf("видимые проекты hal: %v", v)
	}
	_, err = ps.UpdateScheme(ctx, sc.ID, SchemePatchDTO{Grants: map[string][]string{issue.PermBrowse: {"tester"}, issue.PermEdit: {"tester"}}})
	must(err)
	if !ps.Can(ctx, gil, issue.PermEdit, "alfa") {
		t.Error("выданное схемой право не действует")
	}

	// Занятое не удаляется, словарь прав закрыт, схема по умолчанию есть всегда.
	wantErr("удаление роли в схеме", ps.DeleteRole(ctx, "tester"), i18n.ErrConflict)
	wantErr("удаление назначенной схемы", ps.DeleteScheme(ctx, sc.ID), i18n.ErrConflict)
	wantErr("удаление группы-участника", ps.DeleteGroup(ctx, "qa"), i18n.ErrConflict)
	_, err = ps.CreateScheme(ctx, SchemeInputDTO{Name: "Odd", Grants: map[string][]string{"fly": {"tester"}}})
	wantErr("право вне словаря", err, i18n.ErrInvalid)
	_, err = ps.CreateScheme(ctx, SchemeInputDTO{Name: "strict"})
	wantErr("имя схемы занято", err, i18n.ErrConflict)
	off := false
	_, err = ps.UpdateScheme(ctx, sc.ID, SchemePatchDTO{Default: &off})
	must(err) // Strict и так не по умолчанию — нечего менять
	schemes, err := ps.Schemes(ctx)
	must(err)
	var def int64
	for _, x := range schemes {
		if x.Default {
			def = x.ID
		}
	}
	_, err = ps.UpdateScheme(ctx, def, SchemePatchDTO{Default: &off})
	wantErr("снять схему по умолчанию", err, i18n.ErrConflict)
	wantErr("удалить схему по умолчанию", ps.DeleteScheme(ctx, def), i18n.ErrConflict)

	// После освобождения — удаляется.
	must(ps.SetProjectMember(ctx, "alfa", ProjectMemberInputDTO{SubjectKind: issue.SubjectGroup, Subject: "qa"}))
	must(ps.DeleteGroup(ctx, "qa"))
	must(ps.SetProjectScheme(ctx, "alfa", ProjectSchemeInputDTO{}))
	must(ps.DeleteScheme(ctx, sc.ID))
	must(ps.DeleteRole(ctx, "tester"))

	es, err := svc.Audit().Recent(ctx, 100)
	must(err)
	var log []string
	for _, e := range es {
		log = append(log, e.Text)
	}
	all := strings.Join(log, "\n")
	for _, want := range []string{"tester: name «Tester» → «QA engineer»", "«Strict», edit: roles — → tester",
		"Project alfa permission scheme: «(default)» → «Strict»", "Project alfa, group qa: role tester → —",
		"Permission scheme «Strict» deleted", "Role tester («QA engineer») deleted"} {
		if !strings.Contains(all, want) {
			t.Errorf("в журнале нет %q:\n%s", want, all)
		}
	}

	// Участник: роли и схемы — только администратору; участниками распоряжается тот, у кого administer в проекте.
	member := WithPrincipal(ctx, &Principal{UserID: hal, Name: "hal", Roles: map[string]string{}})
	_, err = ps.CreateRole(member, RoleInputDTO{Key: "spy", Name: "Spy"})
	wantErr("роль от участника", err, i18n.ErrForbidden)
	must(ps.SetProjectMember(member, "bravo", ProjectMemberInputDTO{SubjectKind: issue.SubjectUser, Subject: strconv.FormatInt(gil, 10), Role: issue.RoleKeyViewer}))
	wantErr("участники чужого проекта", ps.SetProjectMember(member, "alfa",
		ProjectMemberInputDTO{SubjectKind: issue.SubjectUser, Subject: strconv.FormatInt(gil, 10), Role: issue.RoleKeyViewer}), i18n.ErrForbidden)
	wantErr("схема проекта от участника", ps.SetProjectScheme(member, "bravo", ProjectSchemeInputDTO{}), i18n.ErrForbidden)

	// Кэш на запрос: права считаются один раз, правка в том же запросе их не меняет; новый запрос видит правку.
	req := WithRightsCache(ctx)
	if !ps.Can(req, gil, issue.PermBrowse, "bravo") {
		t.Fatal("gil читатель bravo")
	}
	must(ps.SetProjectMember(ctx, "bravo", ProjectMemberInputDTO{SubjectKind: issue.SubjectUser, Subject: strconv.FormatInt(gil, 10)}))
	if !ps.Can(req, gil, issue.PermBrowse, "bravo") {
		t.Error("в пределах запроса права пересчитались")
	}
	if ps.Can(WithRightsCache(ctx), gil, issue.PermBrowse, "bravo") {
		t.Error("новый запрос не видит снятого участия")
	}

	// Отключённый не может ничего, даже администратор проекта.
	yes := true
	_, err = svc.Users().Update(ctx, hal, UserPatchDTO{Disabled: &yes})
	must(err)
	if ps.Can(ctx, hal, issue.PermBrowse, "bravo") || len(ps.VisibleProjects(ctx, hal)) != 0 {
		t.Error("отключённый сохранил права")
	}
}
