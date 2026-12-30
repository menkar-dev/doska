package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

const (
	reporterRoleName = "Reporter"
	// every run that has something to do writes a journal line starting so: it marks the step as done
	standardNotice = "Default permission scheme "
)

// standardGrants is the default scheme of a board.
func standardGrants() map[string][]string {
	out := readyGrants()
	out[issue.RoleKeyReporter] = []string{issue.PermBrowse, issue.PermCreate, issue.PermComment}
	own := []string{issue.PermEdit, issue.PermTransition, issue.PermComment, issue.PermTake}
	out[issue.RoleKeyAssignee] = own
	out[issue.RoleKeyAuthor] = slices.Clone(own)
	return out
}

// "role/permission", sorted; the roles in skip are left out.
func grantList(g map[string][]string, skip ...string) []string {
	var out []string
	for role, perms := range g {
		if slices.Contains(skip, role) {
			continue
		}
		for _, p := range perms {
			out = append(out, role+"/"+p)
		}
	}
	slices.Sort(out)
	return out
}

func schemeGrants(r pgxRunner, scheme any) (map[string][]string, error) {
	rows, err := r.rows(`SELECT role, permission FROM scheme_grants WHERE scheme_id = ?`, scheme)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, x := range rows {
		out[migStr(x[0])] = append(out[migStr(x[0])], migStr(x[1]))
	}
	return out, nil
}

// Brings the default scheme to the standard table if it still is what an older version made. Only adds rows.
// In a changed scheme only a Contributor that nobody holds and that has no rights is filled.
// A role under a key or name of ours that an administrator made gets nothing.
func adoptStandardScheme(r pgxRunner, stamp string) error {
	ran, err := r.rows(`SELECT 1 FROM audit WHERE author = 'migration' AND subject = 'permissions' AND text LIKE ?`, standardNotice+"%")
	if err != nil || len(ran) > 0 {
		return err
	}
	rows, err := r.rows(`SELECT key, name FROM roles`)
	if err != nil {
		return err
	}
	roles := map[string]string{}
	nameTaken := false
	for _, x := range rows {
		roles[migStr(x[0])] = migStr(x[1])
		nameTaken = nameTaken || strings.EqualFold(migStr(x[1]), reporterRoleName)
	}
	def, err := r.rows(`SELECT id, name FROM permission_schemes WHERE is_default`)
	if err != nil {
		return err
	}
	var have map[string][]string
	name := ""
	if len(def) > 0 {
		name = migStr(def[0][1])
		if have, err = schemeGrants(r, def[0][0]); err != nil {
			return err
		}
	}
	done := slices.Equal(grantList(have), grantList(standardGrants()))

	var skip, notes []string
	switch had, ok := roles[issue.RoleKeyReporter]; {
	case done:
	case ok:
		skip = append(skip, issue.RoleKeyReporter)
		notes = append(notes, "Role "+issue.RoleKeyReporter+" ("+had+") was already there: its rights are left as they are")
	case nameTaken:
		skip = append(skip, issue.RoleKeyReporter)
		notes = append(notes, "Role "+reporterRoleName+" not added, the name is already taken")
	}
	if _, ok := roles[issue.RoleKeyReporter]; !ok && !nameTaken {
		if err := r.exec(`INSERT INTO roles(key, name) VALUES (?, ?)`, issue.RoleKeyReporter, reporterRoleName); err != nil {
			return err
		}
		notes = append(notes, "Added role "+issue.RoleKeyReporter+" (no members)")
	}

	// the limited scheme stays as it was made, even when an administrator chose it as the default
	untouched := len(def) > 0 && name != limitedSchemeName &&
		(slices.Equal(grantList(have), grantList(readyGrants())) || slices.Equal(grantList(have), grantList(seededGrants())))
	switch {
	case done || len(def) == 0:
	case !untouched:
		notes = append(notes, standardNotice+name+" differs from the one an older version made: not brought to the standard one")
		note, err := fillEmptyContributor(r, def[0][0], name, roles[issue.RoleKeyContributor], have[issue.RoleKeyContributor])
		if err != nil {
			return err
		}
		if note != "" {
			notes = append(notes, note)
		}
	default:
		if roles[issue.RoleKeyContributor] != contributorRoleName {
			skip = append(skip, issue.RoleKeyContributor)
			notes = append(notes, "Rights of the role "+issue.RoleKeyContributor+" not added: the board has no role "+contributorRoleName+" under this key")
		}
		old := grantList(have)
		var added []string
		for _, g := range grantList(standardGrants(), skip...) {
			if slices.Contains(old, g) {
				continue
			}
			role, perm, _ := strings.Cut(g, "/")
			if err := r.exec(`INSERT INTO scheme_grants(scheme_id, permission, role) VALUES (?, ?, ?)`, def[0][0], perm, role); err != nil {
				return err
			}
			added = append(added, g)
		}
		notes = append(notes, standardNotice+name+" brought to the standard one, rights added: "+strings.Join(added, ", "))
	}
	for _, n := range notes {
		if err := auditOnce(r, stamp, n); err != nil {
			return err
		}
	}
	return nil
}

// The update to the ready matrix gave Contributor its rights in the limited scheme only. Without members nobody gains.
func fillEmptyContributor(r pgxRunner, scheme any, schemeName, roleName string, have []string) (string, error) {
	want := readyGrants()[issue.RoleKeyContributor]
	if roleName != contributorRoleName || slices.Equal(slices.Sorted(slices.Values(have)), slices.Sorted(slices.Values(want))) {
		return "", nil
	}
	if len(have) > 0 {
		return "Role " + issue.RoleKeyContributor + " has its own rights in scheme " + schemeName + ": left as they are", nil
	}
	members, err := r.rows(`SELECT 1 FROM project_role_members WHERE role = ? LIMIT 1`, issue.RoleKeyContributor)
	if err != nil {
		return "", err
	}
	if len(members) > 0 {
		return "Role " + issue.RoleKeyContributor + " has members and no rights in scheme " + schemeName + ": left without", nil
	}
	for _, p := range want {
		if err := r.exec(`INSERT INTO scheme_grants(scheme_id, permission, role) VALUES (?, ?, ?)`, scheme, p, issue.RoleKeyContributor); err != nil {
			return "", err
		}
	}
	return "Role " + issue.RoleKeyContributor + " had no members and no rights: added in scheme " + schemeName + ": " + strings.Join(want, ", "), nil
}

func migrateStandardSchemePG(ctx context.Context, tx pgx.Tx) error {
	r := pgxRunner{ctx, tx}
	// a board being created gets the table from freshStepPG and has nothing to tell
	fresh, err := r.rows(`SELECT 1 WHERE to_regclass('fresh_init') IS NOT NULL`)
	if err != nil || len(fresh) > 0 {
		return err
	}
	return adoptStandardScheme(r, time.Now().UTC().Format(TimeLayout))
}
