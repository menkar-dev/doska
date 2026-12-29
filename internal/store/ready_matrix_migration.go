package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

const (
	limitedSchemeName   = "Limited contributor"
	contributorRoleName = "Contributor"
	projectOwnerName    = "Project owner"
)

// readyGrants is the matrix "role -> rights": what a fresh board gets as its default scheme.
func readyGrants() map[string][]string {
	out := seededGrants()
	out[issue.RoleKeyContributor] = []string{issue.PermBrowse, issue.PermCreate, issue.PermComment, issue.PermTake}
	out[issue.RoleKeyAssignee] = []string{issue.PermEdit, issue.PermTransition}
	return out
}

// Adds the role and the scheme, gives them to nobody: rights stay as they were. A taken key or name is left alone.
func addReadyMatrix(r migRunner, stamp string) error {
	roles, err := r.rows(`SELECT key, name FROM roles`)
	if err != nil {
		return err
	}
	schemes, err := r.rows(`SELECT id, name, CASE WHEN is_default THEN 1 ELSE 0 END FROM permission_schemes`)
	if err != nil {
		return err
	}
	roleThere := false
	var ours []any // schemes that may already be this matrix: the limited one, or the default of a board born with it
	var taken []string
	for _, x := range roles {
		key, name := migStr(x[0]), migStr(x[1])
		switch {
		case key == issue.RoleKeyContributor:
			roleThere = name == contributorRoleName
			taken = append(taken, "role key "+key)
		case strings.EqualFold(name, contributorRoleName):
			taken = append(taken, "role name "+name+" (key "+key+")")
		}
	}
	for _, x := range schemes {
		if migStr(x[1]) == limitedSchemeName || fmt.Sprint(x[2]) == "1" {
			ours = append(ours, x[0])
		}
		if strings.EqualFold(migStr(x[1]), limitedSchemeName) {
			taken = append(taken, "scheme name "+migStr(x[1]))
		}
	}
	for _, id := range ours {
		if !roleThere {
			break
		}
		if done, err := hasGrants(r, id, readyGrants()); err != nil || done {
			return err
		}
	}
	if len(taken) > 0 {
		slices.Sort(taken)
		return auditOnce(r, stamp, "Role contributor and scheme "+limitedSchemeName+" not added, already taken: "+strings.Join(taken, ", "))
	}
	if err := r.exec(`INSERT INTO roles(key, name) VALUES (?, ?)`, issue.RoleKeyContributor, contributorRoleName); err != nil {
		return err
	}
	ids, err := r.rows(`INSERT INTO permission_schemes(name, is_default) VALUES (?, ?) RETURNING id`, limitedSchemeName, false)
	if err != nil {
		return err
	}
	for role, perms := range readyGrants() {
		for _, p := range perms {
			if err := r.exec(`INSERT INTO scheme_grants(scheme_id, permission, role) VALUES (?, ?, ?)`, ids[0][0], p, role); err != nil {
				return err
			}
		}
	}
	used, err := r.rows(`SELECT 1 WHERE EXISTS (SELECT 1 FROM projects) OR EXISTS (SELECT 1 FROM users WHERE kind <> 'owner')`)
	if err != nil || len(used) == 0 {
		return err
	}
	return auditOnce(r, stamp, "Added role contributor (no members) and permission scheme "+limitedSchemeName+" (no projects)")
}

func hasGrants(r migRunner, scheme any, want map[string][]string) (bool, error) {
	rows, err := r.rows(`SELECT role, permission FROM scheme_grants WHERE scheme_id = ?`, scheme)
	if err != nil {
		return false, err
	}
	n := 0
	for _, perms := range want {
		n += len(perms)
	}
	for _, x := range rows {
		if !slices.Contains(want[migStr(x[0])], migStr(x[1])) {
			return false, nil
		}
	}
	return len(rows) == n, nil
}

func auditOnce(r migRunner, stamp, text string) error {
	have, err := r.rows(`SELECT 1 FROM audit WHERE author = 'migration' AND subject = 'permissions' AND text = ?`, text)
	if err != nil || len(have) > 0 {
		return err
	}
	return r.exec(`INSERT INTO audit(at, author, subject, text) VALUES (?, 'migration', 'permissions', ?)`, stamp, text)
}

// A board created just now has nobody to keep the old rights for: the matrix becomes its default scheme.
func adoptReadyMatrix(r migRunner) error {
	lim, err := r.rows(`SELECT id FROM permission_schemes WHERE name = ? AND NOT is_default`, limitedSchemeName)
	if err != nil || len(lim) == 0 {
		return err
	}
	def, err := r.rows(`SELECT id FROM permission_schemes WHERE is_default`)
	if err != nil || len(def) == 0 {
		return err
	}
	id, from := def[0][0], lim[0][0]
	if err := r.exec(`DELETE FROM scheme_grants WHERE scheme_id = ?`, id); err != nil {
		return err
	}
	if err := r.exec(`UPDATE scheme_grants SET scheme_id = ? WHERE scheme_id = ?`, id, from); err != nil {
		return err
	}
	if err := r.exec(`DELETE FROM permission_schemes WHERE id = ?`, from); err != nil {
		return err
	}
	return r.exec(`UPDATE roles SET name = ? WHERE key = ? AND name = 'Administrator'`, projectOwnerName, issue.RoleKeyAdministrator)
}

func migrateReadyMatrixSQLite(ctx context.Context, tx *sql.Tx) error {
	return addReadyMatrix(sqlRunner{ctx, tx}, time.Now().UTC().Format(TimeLayout))
}

func adoptReadyMatrixSQLite(ctx context.Context, conn *sql.Conn) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := adoptReadyMatrix(sqlRunner{ctx, tx}); err != nil {
		return err
	}
	return tx.Commit()
}

func adoptReadyMatrixPG(ctx context.Context, conn *pgx.Conn) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := adoptReadyMatrix(pgxRunner{ctx, tx}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func migrateReadyMatrixPG(ctx context.Context, tx pgx.Tx) error {
	return addReadyMatrix(pgxRunner{ctx, tx}, time.Now().UTC().Format(TimeLayout))
}
