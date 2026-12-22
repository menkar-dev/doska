package issue

import (
	"fmt"
	"strings"
	"testing"
)

// Решатель прав на фактах: прямая выдача, выдача через группу, нет выдачи, отключённый, глобальный администратор,
// проект без участников, область без проекта. Имена выдуманные.

func rightsFacts(members ...ProjectMember) RightsFacts {
	return RightsFacts{
		Members:       members,
		Projects:      map[string]int64{"alfa": 0, "bravo": 0, "empty": 0, "strict": 2},
		DefaultScheme: 1,
		Grants: map[int64]map[string][]string{
			1: {
				RoleKeyViewer:    {PermBrowse},
				RoleKeyDeveloper: {PermBrowse, PermCreate, PermEdit, PermTransition, PermComment},
			},
			// Схема, где у разработчика нет browse: остальные его права без видимости не действуют.
			2: {RoleKeyDeveloper: {PermEdit}},
		},
	}
}

func TestRightsResolver(t *testing.T) {
	direct := ProjectMember{Project: "alfa", SubjectKind: SubjectUser, Subject: "7", Role: RoleKeyDeveloper}
	viaGroup := ProjectMember{Project: "bravo", SubjectKind: SubjectGroup, Subject: "qa", Role: RoleKeyViewer}
	noBrowse := ProjectMember{Project: "strict", SubjectKind: SubjectUser, Subject: "7", Role: RoleKeyDeveloper}

	cases := []struct {
		name    string
		facts   RightsFacts
		perm    string
		project string
		want    bool
	}{
		{"прямая выдача: правка", rightsFacts(direct), PermEdit, "alfa", true},
		{"прямая выдача: права нет в роли", rightsFacts(direct), PermDelete, "alfa", false},
		{"через группу: просмотр", rightsFacts(viaGroup), PermBrowse, "bravo", true},
		{"через группу: правки нет", rightsFacts(viaGroup), PermEdit, "bravo", false},
		{"нет выдачи в проекте", rightsFacts(direct), PermBrowse, "bravo", false},
		{"без browse остальное не действует", rightsFacts(noBrowse), PermEdit, "strict", false},
		{"проект без участников", rightsFacts(direct), PermBrowse, "empty", false},
		{"нет такого проекта", rightsFacts(direct), PermBrowse, "zulu", false},
		{"неизвестное право", rightsFacts(direct), "fly", "alfa", false},
		{"отключённый", func() RightsFacts { f := rightsFacts(direct); f.Disabled = true; return f }(), PermBrowse, "alfa", false},
		{"отключённый администратор", func() RightsFacts { f := rightsFacts(); f.Admin, f.Disabled = true, true; return f }(), PermBrowse, "alfa", false},
		{"глобальный администратор", func() RightsFacts { f := rightsFacts(); f.Admin = true; return f }(), PermAdminister, "empty", true},
		{"без проекта: видно всем", rightsFacts(), PermBrowse, NoProject, true},
		{"без проекта: правки нет", rightsFacts(direct), PermEdit, NoProject, false},
	}
	for _, c := range cases {
		if got := ComputeRights(c.facts).Can(c.perm, c.project); got != c.want {
			t.Errorf("%s: Can(%s, %q) = %v, ждали %v", c.name, c.perm, c.project, got, c.want)
		}
	}
	var none *Rights
	if none.Can(PermBrowse, NoProject) || len(none.VisibleProjects()) != 0 {
		t.Error("нет прав — нет ничего")
	}
}

func TestVisibleProjects(t *testing.T) {
	v := ComputeRights(rightsFacts(
		ProjectMember{Project: "alfa", SubjectKind: SubjectUser, Subject: "7", Role: RoleKeyViewer},
		ProjectMember{Project: "strict", SubjectKind: SubjectUser, Subject: "7", Role: RoleKeyDeveloper},
	)).VisibleProjects()
	if len(v) != 2 || !v["alfa"] || !v[NoProject] {
		t.Fatalf("видимые проекты участника: %v", v)
	}
	f := rightsFacts()
	f.Admin = true
	if v := ComputeRights(f).VisibleProjects(); len(v) != 5 {
		t.Fatalf("администратору видно всё и область без проекта: %v", v)
	}
	f.Disabled = true
	if v := ComputeRights(f).VisibleProjects(); len(v) != 0 {
		t.Fatalf("отключённому не видно ничего: %v", v)
	}
}

func TestProjectViewers(t *testing.T) {
	users := []*User{{ID: 1, Kind: KindOwner, Role: RoleAdmin}, {ID: 2, Role: RoleMember}, {ID: 3, Role: RoleMember},
		{ID: 4, Role: RoleMember, Disabled: true}, {ID: 5, Role: RoleMember}, {ID: 6, Role: RoleMember}}
	members := []*ProjectMember{
		{SubjectKind: SubjectUser, Subject: "2", Role: "lead"}, {SubjectKind: SubjectGroup, Subject: "ops", Role: "viewer"},
		{SubjectKind: SubjectUser, Subject: "4", Role: "viewer"}, {SubjectKind: SubjectUser, Subject: "5", Role: "blind"},
		{SubjectKind: SubjectGroup, Subject: "gone", Role: "viewer"},
	}
	groups := []*Group{{Key: "ops", Members: []int64{2, 3, 4}}, {Key: "other", Members: []int64{6}}}
	got := ""
	for _, v := range ProjectViewers(users, members, groups, map[string][]string{PermBrowse: {"lead", "viewer"}, PermEdit: {"blind"}}) {
		got += fmt.Sprintf("%d:%v:%s ", v.User.ID, v.Admin, strings.Join(v.Roles, "+"))
	}
	if want := "1:true: 2:false:lead+viewer 3:false:viewer "; got != want {
		t.Fatalf("видят %q, ждали %q", got, want)
	}
}
