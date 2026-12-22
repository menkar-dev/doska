package service

import "github.com/menkar-dev/doska/internal/issue"

type RoleDTO struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type RoleInputDTO struct {
	Key  string
	Name string
}

type GroupDTO struct {
	Key     string  `json:"key"`
	Name    string  `json:"name"`
	Members []int64 `json:"members"`
}

type GroupInputDTO struct {
	Key     string
	Name    string
	Members []int64
}

// GroupPatchDTO — nil — поле не меняется; Members — состав целиком.
type GroupPatchDTO struct {
	Name    *string       `json:"name"`
	Members *[]int64      `json:"members"`
	IfSeen  *GroupSeenDTO `json:"if_seen"`
}

// GroupSeenDTO — значения, которые видел клиент: изменённое с тех пор — отказ 409; nil — без проверки.
type GroupSeenDTO struct {
	Name    *string  `json:"name"`
	Members *[]int64 `json:"members"`
}

// SchemeDTO — схема прав: право -> роли; права без ролей в Grants не попадают.
type SchemeDTO struct {
	ID      int64               `json:"id"`
	Name    string              `json:"name"`
	Default bool                `json:"is_default"`
	Grants  map[string][]string `json:"grants"`
}

type SchemeInputDTO struct {
	Name   string
	Grants map[string][]string
}

// SchemePatchDTO — nil — не меняется; Grants — выдача целиком.
type SchemePatchDTO struct {
	Name    *string             `json:"name"`
	Default *bool               `json:"is_default"`
	Grants  map[string][]string `json:"grants"`
	IfSeen  *SchemeSeenDTO      `json:"if_seen"`
}

// SchemeSeenDTO — как GroupSeenDTO.
type SchemeSeenDTO struct {
	Name    *string             `json:"name"`
	Default *int64              `json:"default_scheme"` // номер схемы, которая была схемой по умолчанию
	Grants  map[string][]string `json:"grants"`
}

type ProjectMemberDTO struct {
	SubjectKind string `json:"subject_kind"`
	Subject     string `json:"subject"`
	Role        string `json:"role"`
}

// ProjectAccessDTO — схема проекта (0 — по умолчанию) и участники.
type ProjectAccessDTO struct {
	Project string              `json:"project"`
	Scheme  int64               `json:"permission_scheme"`
	Members []*ProjectMemberDTO `json:"members"`
}

// PersonDTO — участник или кандидат: пользователь или группа с именем для показа.
type PersonDTO struct {
	SubjectKind string
	Subject     string
	Label       string
	Name        string
	Kind        string // owner, human, agent или group
	Role        string
	Size        int // человек в группе
	Disabled    bool
}

// SchemeRefDTO — схема без выдачи: для выбора.
type SchemeRefDTO struct {
	ID      int64
	Name    string
	Default bool
}

// ViewerDTO — кто видит проект: глобальный администратор или по ролям (их названия).
type ViewerDTO struct {
	Label string
	Admin bool
	Roles []string
}

// ProjectPeopleDTO — страница участников проекта; Scheme 0 — схема по умолчанию.
type ProjectPeopleDTO struct {
	Scheme     int64
	SchemeName string
	Schemes    []SchemeRefDTO
	Roles      []*RoleDTO
	Members    []PersonDTO
	Candidates []PersonDTO
	Viewers    []ViewerDTO
}

// ProjectMemberInputDTO — пустая роль снимает участие.
type ProjectMemberInputDTO struct {
	SubjectKind string         `json:"subject_kind"`
	Subject     string         `json:"subject"`
	Role        string         `json:"role"`
	IfSeen      *MemberSeenDTO `json:"if_seen"`
}

// MemberSeenDTO — роль, которую видел клиент; пустая — участника не было. Другая сейчас — отказ 409.
type MemberSeenDTO struct {
	Role *string `json:"role"`
}

func (s *MemberSeenDTO) model() *issue.MemberSeen {
	if s == nil {
		return nil
	}
	return &issue.MemberSeen{Role: s.Role}
}

// ProjectSchemeInputDTO — Scheme 0 — схема по умолчанию.
type ProjectSchemeInputDTO struct {
	Scheme int64                 `json:"scheme"`
	IfSeen *ProjectSchemeSeenDTO `json:"if_seen"`
}

type ProjectSchemeSeenDTO struct {
	Scheme *int64 `json:"scheme"`
}

func (s *ProjectSchemeSeenDTO) model() *issue.ProjectSchemeSeen {
	if s == nil {
		return nil
	}
	return &issue.ProjectSchemeSeen{Scheme: s.Scheme}
}

func (in GroupPatchDTO) model() issue.GroupPatch {
	p := issue.GroupPatch{Name: in.Name, Members: in.Members}
	if s := in.IfSeen; s != nil {
		p.IfSeen = &issue.GroupSeen{Name: s.Name, Members: s.Members}
	}
	return p
}

func (in SchemePatchDTO) model() issue.SchemePatch {
	p := issue.SchemePatch{Name: in.Name, Default: in.Default, Grants: in.Grants}
	if s := in.IfSeen; s != nil {
		p.IfSeen = &issue.SchemeSeen{Name: s.Name, Default: s.Default, Grants: s.Grants}
	}
	return p
}

func roleDTO(r *issue.Role) *RoleDTO {
	if r == nil {
		return nil
	}
	return &RoleDTO{Key: r.Key, Name: r.Name}
}

func roleDTOs(rs []*issue.Role) []*RoleDTO {
	out := make([]*RoleDTO, 0, len(rs))
	for _, r := range rs {
		out = append(out, roleDTO(r))
	}
	return out
}

func groupDTO(g *issue.Group) *GroupDTO {
	if g == nil {
		return nil
	}
	m := g.Members
	if m == nil {
		m = []int64{}
	}
	return &GroupDTO{Key: g.Key, Name: g.Name, Members: m}
}

func groupDTOs(gs []*issue.Group) []*GroupDTO {
	out := make([]*GroupDTO, 0, len(gs))
	for _, g := range gs {
		out = append(out, groupDTO(g))
	}
	return out
}

func schemeDTO(s *issue.PermissionScheme) *SchemeDTO {
	if s == nil {
		return nil
	}
	g := s.Grants
	if g == nil {
		g = map[string][]string{}
	}
	return &SchemeDTO{ID: s.ID, Name: s.Name, Default: s.Default, Grants: g}
}

func schemeDTOs(xs []*issue.PermissionScheme) []*SchemeDTO {
	out := make([]*SchemeDTO, 0, len(xs))
	for _, x := range xs {
		out = append(out, schemeDTO(x))
	}
	return out
}

func projectMemberDTOs(ms []*issue.ProjectMember) []*ProjectMemberDTO {
	out := make([]*ProjectMemberDTO, 0, len(ms))
	for _, m := range ms {
		out = append(out, &ProjectMemberDTO{SubjectKind: m.SubjectKind, Subject: m.Subject, Role: m.Role})
	}
	return out
}
