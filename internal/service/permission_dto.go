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

// nil leaves a field as it is; Members replaces the whole list.
type GroupPatchDTO struct {
	Name    *string       `json:"name"`
	Members *[]int64      `json:"members"`
	IfSeen  *GroupSeenDTO `json:"if_seen"`
}

// 409 when it changed since then; nil skips the check
type GroupSeenDTO struct {
	Name    *string  `json:"name"`
	Members *[]int64 `json:"members"`
}

// Permissions without roles are left out of Grants.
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

// nil leaves a field as it is; Grants replaces the whole set.
type SchemePatchDTO struct {
	Name    *string             `json:"name"`
	Default *bool               `json:"is_default"`
	Grants  map[string][]string `json:"grants"`
	IfSeen  *SchemeSeenDTO      `json:"if_seen"`
}

type SchemeSeenDTO struct {
	Name    *string             `json:"name"`
	Default *int64              `json:"default_scheme"` // number of the former default scheme
	Grants  map[string][]string `json:"grants"`
}

type ProjectMemberDTO struct {
	SubjectKind string `json:"subject_kind"`
	Subject     string `json:"subject"`
	Role        string `json:"role"`
}

// 0 means the default
type ProjectAccessDTO struct {
	Project string              `json:"project"`
	Scheme  int64               `json:"permission_scheme"`
	Members []*ProjectMemberDTO `json:"members"`
}

type PersonDTO struct {
	SubjectKind string
	Subject     string
	Label       string
	Name        string
	Kind        string // owner, human, agent or group
	Role        string
	Size        int // number of people in a group
	Disabled    bool
}

type SchemeRefDTO struct {
	ID      int64
	Name    string
	Default bool
}

// role names
type ViewerDTO struct {
	Label string
	Admin bool
	Roles []string
}

// Scheme 0 is the default.
type ProjectPeopleDTO struct {
	Scheme     int64
	SchemeName string
	Schemes    []SchemeRefDTO
	Roles      []*RoleDTO
	Members    []PersonDTO
	Candidates []PersonDTO
	Viewers    []ViewerDTO
}

// An empty role removes the membership.
type ProjectMemberInputDTO struct {
	SubjectKind string         `json:"subject_kind"`
	Subject     string         `json:"subject"`
	Role        string         `json:"role"`
	IfSeen      *MemberSeenDTO `json:"if_seen"`
	DryRun      bool           `json:"dry_run"`
	IfPreview   string         `json:"if_preview"` // preview of the dry run the person confirmed
}

// Empty when there was no member; 409 when it differs now.
type MemberSeenDTO struct {
	Role *string `json:"role"`
}

func (s *MemberSeenDTO) model() *issue.MemberSeen {
	if s == nil {
		return nil
	}
	return &issue.MemberSeen{Role: s.Role}
}

// 0 means the default
type ProjectSchemeInputDTO struct {
	Scheme    int64                 `json:"scheme"`
	IfSeen    *ProjectSchemeSeenDTO `json:"if_seen"`
	DryRun    bool                  `json:"dry_run"`
	IfPreview string                `json:"if_preview"`
}

type RightsChangeDTO struct {
	UserID    int64    `json:"user_id"`
	Label     string   `json:"label"`
	Name      string   `json:"name,omitempty"`
	Kind      string   `json:"kind"`
	Gained    []string `json:"gained,omitempty"`
	Lost      []string `json:"lost,omitempty"`
	OwnGained []string `json:"own_gained,omitempty"` // only on issues assigned to the account
	OwnLost   []string `json:"own_lost,omitempty"`
	// only on issues the account created
	AuthorGained []string `json:"author_gained,omitempty"`
	AuthorLost   []string `json:"author_lost,omitempty"`
}

type RightsPreviewDTO struct {
	DryRun  bool               `json:"dry_run"`
	Changes []*RightsChangeDTO `json:"changes"`
	Preview string             `json:"preview"`
}

func rightsPreviewDTO(p *issue.RightsPreview) *RightsPreviewDTO {
	if p == nil {
		return nil
	}
	out := &RightsPreviewDTO{DryRun: true, Changes: []*RightsChangeDTO{}, Preview: p.Stamp}
	for _, x := range p.Changes {
		u := userDTO(x.User)
		out.Changes = append(out.Changes, &RightsChangeDTO{UserID: u.ID, Label: u.Login(), Name: u.Name, Kind: u.Kind,
			Gained: x.Gained, Lost: x.Lost, OwnGained: x.OwnGained, OwnLost: x.OwnLost,
			AuthorGained: x.AuthorGained, AuthorLost: x.AuthorLost})
	}
	return out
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
