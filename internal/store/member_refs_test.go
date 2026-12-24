package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

// Выдуманная доска в прежней форме участников: люди, агент, отключённый, группы, своя схема без edit и две
// висячие строки: пользователя 99 и группы ghosts нет, а '02', ' 3' и 'DEVS' записаны неканонически
// и прав никогда не давали.
var memberRefsSeed = []string{
	`INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('alfa', 'Alfa', 1, '2026-01-01T00:00:00Z'),
		('bravo', 'Bravo', 1, '2026-01-01T00:00:00Z'), ('charlie', 'Charlie', 1, '2026-01-01T00:00:00Z')`,
	`INSERT INTO users(id, username, name, role, kind, author, created_at) VALUES
		(1, 'owner', 'Owner', 'admin', 'owner', 'владелец', '2026-01-01T00:00:00Z'),
		(2, 'eve', 'Eve', 'member', 'human', 'eve', '2026-01-01T00:00:00Z'),
		(3, 'vic', 'Vic', 'member', 'human', 'vic', '2026-01-01T00:00:00Z'),
		(4, 'dan', 'Dan', 'member', 'human', 'dan', '2026-01-01T00:00:00Z'),
		(10, 'zoe', 'Zoe', 'member', 'human', 'zoe', '2026-01-01T00:00:00Z'),
		(11, '~bot', 'bot-kilo', 'member', 'agent', 'bot-kilo', '2026-01-01T00:00:00Z')`,
	`UPDATE users SET disabled_at = '2026-01-02T00:00:00Z' WHERE id = 4`,
	`INSERT INTO user_groups(key, name) VALUES ('devs', 'Devs'), ('qa', 'QA')`,
	`INSERT INTO group_members(group_key, user_id) VALUES ('devs', 2), ('devs', 10), ('qa', 3), ('qa', 4)`,
	`INSERT INTO permission_schemes(name) VALUES ('Quiet')`,
	`INSERT INTO scheme_grants(scheme_id, permission, role) SELECT id, 'browse', 'developer' FROM permission_schemes WHERE name = 'Quiet'`,
	`UPDATE projects SET permission_scheme = (SELECT id FROM permission_schemes WHERE name = 'Quiet') WHERE key = 'charlie'`,
	`INSERT INTO project_role_members(project, subject_kind, subject, role) VALUES
		('alfa', 'user', '2', 'viewer'), ('alfa', 'group', 'devs', 'developer'), ('alfa', 'user', '4', 'administrator'),
		('alfa', 'user', '10', 'viewer'), ('bravo', 'user', '3', 'administrator'), ('bravo', 'group', 'qa', 'viewer'),
		('charlie', 'group', 'devs', 'developer'), ('charlie', 'user', '11', 'developer'),
		('alfa', 'user', '99', 'administrator'), ('bravo', 'group', 'ghosts', 'developer'),
		('bravo', 'user', '02', 'administrator'), ('bravo', 'user', ' 3', 'developer'), ('charlie', 'group', 'DEVS', 'administrator')`,
}

var memberRefsUsers = []int64{1, 2, 3, 4, 10, 11}

// Запросы прежней формы — эталон «до».
const oldLegacyRows = `SELECT project || ':' || user_id || ':' || MIN(role) FROM (
	SELECT m.project, u.id AS user_id, CASE WHEN EXISTS (SELECT 1 FROM scheme_grants g WHERE g.role = m.role AND g.permission = 'edit'
		AND g.scheme_id = COALESCE(p.permission_scheme, (SELECT id FROM permission_schemes WHERE is_default)))
		THEN 'editor' ELSE 'viewer' END AS role
	FROM project_role_members m JOIN projects p ON p.key = m.project
	JOIN users u ON (m.subject_kind = 'user' AND CAST(u.id AS TEXT) = m.subject)
		OR (m.subject_kind = 'group' AND u.id IN (SELECT user_id FROM group_members WHERE group_key = m.subject))
	WHERE u.kind <> 'agent' AND EXISTS (SELECT 1 FROM scheme_grants g WHERE g.role = m.role AND g.permission = 'browse'
		AND g.scheme_id = COALESCE(p.permission_scheme, (SELECT id FROM permission_schemes WHERE is_default)))
) x GROUP BY project, user_id ORDER BY 1`

type memberRefsBefore struct {
	members map[int64][]issue.ProjectMember
	legacy  []string
}

func memberRefsStrings(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	out, err := StringList(context.Background(), db, q)
	Must(t, err)
	slices.Sort(out)
	return out
}

func seedMemberRefs(t *testing.T, db *sql.DB) memberRefsBefore {
	t.Helper()
	for _, q := range memberRefsSeed {
		MustExec(t, db, q)
	}
	b := memberRefsBefore{members: map[int64][]issue.ProjectMember{}, legacy: memberRefsStrings(t, db, oldLegacyRows)}
	for _, id := range memberRefsUsers {
		ms, err := scanMembers(db.Query(fmt.Sprintf(`SELECT project, subject_kind, subject, role FROM project_role_members
			WHERE (subject_kind = 'user' AND subject = '%d')
				OR (subject_kind = 'group' AND subject IN (SELECT group_key FROM group_members WHERE user_id = %d))`, id, id)))
		Must(t, err)
		for _, m := range ms {
			b.members[id] = append(b.members[id], *m)
		}
	}
	return b
}

func checkMemberRefs(t *testing.T, s *Store, b memberRefsBefore) {
	t.Helper()
	ctx := context.Background()
	projects := []string{"alfa", "bravo", "charlie"}
	for _, id := range memberRefsUsers {
		f, found, err := s.PermissionRepo().RightsFacts(ctx, id)
		Must(t, err)
		if !found {
			t.Fatalf("нет пользователя %d", id)
		}
		after := issue.ComputeRights(f)
		f.Members = b.members[id]
		before := issue.ComputeRights(f)
		for _, k := range projects {
			for _, perm := range issue.Permissions {
				if before.Can(perm, k) != after.Can(perm, k) {
					t.Errorf("пользователь %d, %s в %s: было %v, стало %v", id, perm, k, before.Can(perm, k), after.Can(perm, k))
				}
			}
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	Must(t, err)
	Must(t, syncLegacyMembers(ctx, tx))
	Must(t, tx.Commit())
	if got := memberRefsStrings(t, s.DB, `SELECT project || ':' || user_id || ':' || role FROM project_members`); !slices.Equal(got, b.legacy) {
		t.Errorf("project_members: %v, было %v", got, b.legacy)
	}

	ms, err := s.PermissionRepo().ProjectMembers(ctx, "alfa")
	Must(t, err)
	var got []string
	for _, m := range ms {
		got = append(got, m.SubjectKind+":"+m.Subject+":"+m.Role)
	}
	want := "group:devs:developer user:10:viewer user:2:viewer user:4:administrator"
	if strings.Join(got, " ") != want {
		t.Errorf("участники alfa: %v, ждали %s", got, want)
	}

	// №38: людям и владельцу — привязка встроенного входа, агенту — нет.
	ids := memberRefsStrings(t, s.DB, `SELECT provider || ':' || subject || ':' || user_id FROM user_identities`)
	if want := []string{"builtin:dan:4", "builtin:eve:2", "builtin:owner:1", "builtin:vic:3", "builtin:zoe:10"}; !slices.Equal(ids, want) {
		t.Errorf("привязки после миграции: %v, ждали %v", ids, want)
	}

	// владелец без пароля входит общим токеном сразу после миграции
	if u, found, err := issue.LoginUser(ctx, s.UserRepo(), issue.ProviderLegacy, "owner"); err != nil || !found || u.ID != 1 {
		t.Errorf("вход владельца общим токеном: %v %v %v", u, found, err)
	}
	// учётка без привязки получает её вместе с паролем
	MustExec(t, s.DB, `DELETE FROM user_identities WHERE user_id = 3`)
	Must(t, s.SetPassword(ctx, "vic", "vic-password-1"))
	if _, found, err := issue.LoginUser(ctx, s.UserRepo(), issue.ProviderBuiltin, "vic"); err != nil || !found {
		t.Errorf("после смены пароля привязки нет: %v", err)
	}

	audit := memberRefsStrings(t, s.DB, `SELECT text FROM audit WHERE subject = 'project_role_members'`)
	if len(audit) != 1 || !strings.Contains(audit[0], `(5)`) {
		t.Errorf("журнал отброшенных строк: %v", audit)
	}
	for _, subject := range []string{"99", "ghosts", "02", " 3", "DEVS"} {
		if !strings.Contains(strings.Join(audit, " "), `"`+subject+`"`) {
			t.Errorf("в журнале нет отброшенного %q: %v", subject, audit)
		}
	}

	for name, values := range map[string]string{
		"нет пользователя":      `'bravo', 99, NULL`,
		"нет группы":            `'bravo', NULL, 'ghosts'`,
		"оба поля":              `'bravo', 2, 'devs'`,
		"ни одного":             `'bravo', NULL, NULL`,
		"вторая роль":           `'alfa', 2, NULL`,
		"вторая роль группы":    `'alfa', NULL, 'devs'`,
		"несуществующий проект": `'nope', 2, NULL`,
	} {
		if _, err := s.DB.Exec(`INSERT INTO project_role_members(project, user_id, group_key, role) VALUES (` + values + `, 'viewer')`); err == nil {
			t.Errorf("%s: база приняла строку", name)
		}
	}

	rows := `SELECT project || ':' || COALESCE(group_key, CAST(user_id AS TEXT)) FROM project_role_members`
	all := memberRefsStrings(t, s.DB, rows)
	MustExec(t, s.DB, `DELETE FROM users WHERE id = 10`)
	MustExec(t, s.DB, `DELETE FROM user_groups WHERE key = 'devs'`)
	rest := slices.DeleteFunc(all, func(r string) bool { return r == "alfa:10" || r == "alfa:devs" || r == "charlie:devs" })
	if got := memberRefsStrings(t, s.DB, rows); !slices.Equal(got, rest) {
		t.Errorf("после удаления пользователя и группы: %v, ждали %v", got, rest)
	}
}
