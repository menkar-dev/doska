package issue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
)

// RightsChange is what one account gains and loses in one project. Own* are rights held only on issues assigned to it.
type RightsChange struct {
	User      *User
	Gained    []string
	Lost      []string
	OwnGained []string
	OwnLost   []string
	// the same for issues the account created
	AuthorGained []string
	AuthorLost   []string
}

type RightsPreview struct {
	Changes []RightsChange
	// Stamp identifies what was shown: saving with it fails once the effect differs.
	Stamp string
}

type projectState struct {
	scheme  int64
	members []ProjectMember
}

type rightsChange struct {
	what  string
	apply func(*projectState)
}

func schemeChange(id int64) rightsChange {
	return rightsChange{"scheme:" + strconv.FormatInt(id, 10), func(s *projectState) { s.scheme = id }}
}

func roleChange(m ProjectMember) rightsChange {
	return rightsChange{"member:" + m.SubjectKind + ":" + m.Subject + ":" + m.Role, func(s *projectState) {
		s.members = slices.DeleteFunc(s.members, func(x ProjectMember) bool {
			return x.SubjectKind == m.SubjectKind && x.Subject == m.Subject
		})
		if m.Role != "" {
			s.members = append(s.members, m)
		}
	}}
}

func PreviewProjectScheme(ctx context.Context, r PermissionRepo, project string, id int64, seen *ProjectSchemeSeen) (*RightsPreview, error) {
	if err := seenPair(seen != nil, seen != nil && seen.Scheme != nil, "scheme"); err != nil {
		return nil, err
	}
	old, err := loadProjectScheme(ctx, r, project)
	if err != nil {
		return nil, err
	}
	if _, err := schemeLabel(ctx, r, id); err != nil {
		return nil, err
	}
	if old != id {
		if err := checkProjectSchemeSeen(ctx, r, seen, old); err != nil {
			return nil, err
		}
	}
	return previewRights(ctx, r, project, schemeChange(id))
}

func PreviewProjectMember(ctx context.Context, r PermissionRepo, m ProjectMember, seen *MemberSeen) (*RightsPreview, error) {
	if err := seenPair(seen != nil, seen != nil && seen.Role != nil, "role"); err != nil {
		return nil, err
	}
	if _, err := loadProjectScheme(ctx, r, m.Project); err != nil {
		return nil, err
	}
	if err := normMember(ctx, r, &m); err != nil {
		return nil, err
	}
	old, err := memberRole(ctx, r, m)
	if err != nil {
		return nil, err
	}
	if old != m.Role {
		if err := checkMemberSeen(ctx, r, seen, m, old); err != nil {
			return nil, err
		}
	}
	return previewRights(ctx, r, m.Project, roleChange(m))
}

func checkPreview(ctx context.Context, r PermissionRepo, project string, c rightsChange, stamp string) error {
	if stamp == "" {
		return nil
	}
	now, err := previewRights(ctx, r, project, c)
	if err != nil || now.Stamp == stamp {
		return err
	}
	return i18n.Conflict("err.conflict.preview")
}

func previewRights(ctx context.Context, r PermissionRepo, project string, c rightsChange) (*RightsPreview, error) {
	users, err := r.Accounts(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := r.Groups(ctx)
	if err != nil {
		return nil, err
	}
	schemes, err := r.Schemes(ctx)
	if err != nil {
		return nil, err
	}
	var before projectState
	if before.scheme, err = loadProjectScheme(ctx, r, project); err != nil {
		return nil, err
	}
	ms, err := r.ProjectMembers(ctx, project)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		before.members = append(before.members, *m)
	}
	after := projectState{before.scheme, slices.Clone(before.members)}
	c.apply(&after)

	var def int64
	grants := map[int64]map[string][]string{} // scheme -> role -> rights, as RightsFacts wants it
	for _, s := range schemes {
		if s.Default {
			def = s.ID
		}
		byRole := map[string][]string{}
		for perm, roles := range s.Grants {
			for _, role := range roles {
				byRole[role] = append(byRole[role], perm)
			}
		}
		grants[s.ID] = byRole
	}
	rights := func(u *User, st projectState) *Rights {
		f := RightsFacts{Admin: GlobalAdmin(u.Role, u.Kind), Disabled: u.Disabled,
			Projects: map[string]int64{project: st.scheme}, DefaultScheme: def, Grants: grants}
		for _, m := range st.members {
			if memberCovers(m, u.ID, groups) {
				f.Members = append(f.Members, m)
			}
		}
		return ComputeRights(f)
	}

	out := &RightsPreview{Changes: []RightsChange{}}
	for _, u := range users {
		was, will := rights(u, before), rights(u, after)
		x := RightsChange{User: u}
		for _, p := range Permissions {
			can, could := will.Can(p, project), was.Can(p, project)
			own, owned := !can && will.Own(p, project), !could && was.Own(p, project)
			if can && !could {
				x.Gained = append(x.Gained, p)
			}
			if could && !can {
				x.Lost = append(x.Lost, p)
			}
			if own && !owned {
				x.OwnGained = append(x.OwnGained, p)
			}
			if owned && !own && !can {
				x.OwnLost = append(x.OwnLost, p)
			}
			author, authored := !can && will.Authored(p, project), !could && was.Authored(p, project)
			if author && !authored {
				x.AuthorGained = append(x.AuthorGained, p)
			}
			if authored && !author && !can {
				x.AuthorLost = append(x.AuthorLost, p)
			}
		}
		if len(x.Gained)+len(x.Lost)+len(x.OwnGained)+len(x.OwnLost)+len(x.AuthorGained)+len(x.AuthorLost) > 0 {
			out.Changes = append(out.Changes, x)
		}
	}
	type row struct {
		ID                               int64
		Gained, Lost, OwnGained, OwnLost []string
		AuthorGained, AuthorLost         []string `json:",omitempty"`
	}
	rows := make([]row, len(out.Changes))
	for i, x := range out.Changes {
		rows[i] = row{x.User.ID, x.Gained, x.Lost, x.OwnGained, x.OwnLost, x.AuthorGained, x.AuthorLost}
	}
	b, err := json.Marshal([]any{project, c.what, rows})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(b)
	out.Stamp = hex.EncodeToString(sum[:])
	return out, nil
}

func memberCovers(m ProjectMember, user int64, groups []*Group) bool {
	if m.SubjectKind == SubjectUser {
		return m.Subject == strconv.FormatInt(user, 10)
	}
	return slices.ContainsFunc(groups, func(g *Group) bool { return g.Key == m.Subject && slices.Contains(g.Members, user) })
}
