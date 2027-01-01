package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestPgUpgradeToLaunch(t *testing.T) {
	raw := PgAdminURL(t)
	ctx := context.Background()
	_, admin, err := PgTemplate(raw)
	Must(t, err)

	all := PgMigrations
	base := all[:slices.Index(all, "schema_pg_016_next_sprint.sql")]
	const next, imports, runs = "schema_pg_016_next_sprint.sql", "schema_pg_017_task_imports.sql", "schema_pg_018_runs.sql"
	for name, extra := range map[string][]string{
		"19":                      nil,
		"20 without runs":         {next},
		"20 with runs":            {runs},
		"21 without runs":         {next, imports},
		"21 runs, no imports":     {next, runs},
		"21 runs, no next_sprint": {runs, imports},
	} {
		t.Run(name, func(t *testing.T) {
			db := PgRandName("tb_runs_")
			_, err := admin.ExecContext(ctx, `CREATE DATABASE `+db)
			Must(t, err)
			t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+db+` WITH (FORCE)`) })
			url := PgDBURL(raw, db)

			PgMigrations = append(slices.Clone(base), extra...)
			err = MigratePG(ctx, url)
			PgMigrations = all
			Must(t, err)

			Must(t, MigratePG(ctx, url))
			s, err := OpenPG(url, time.Hour)
			Must(t, err)
			defer s.Close()
			for _, q := range []string{
				`SELECT COUNT(*) FROM task_imports`,
				`SELECT COUNT(*) FROM agent_runs`, `SELECT COUNT(*) FROM launch_home`, `SELECT COUNT(*) FROM runner_projects`,
			} {
				var n int
				Must(t, s.DB.QueryRow(q).Scan(&n))
			}
		})
	}
}

func TestPgUpgradeResetsOldLaunch(t *testing.T) {
	raw := PgAdminURL(t)
	ctx := context.Background()
	_, admin, err := PgTemplate(raw)
	Must(t, err)
	all := PgMigrations
	defer func() { PgMigrations = all }()
	for name, used := range map[string]bool{"used": true, "empty": false} {
		t.Run(name, func(t *testing.T) {
			db := PgRandName("tb_reset_")
			_, err := admin.ExecContext(ctx, `CREATE DATABASE `+db)
			Must(t, err)
			t.Cleanup(func() { admin.ExecContext(ctx, `DROP DATABASE `+db+` WITH (FORCE)`) })
			url := PgDBURL(raw, db)

			PgMigrations = all[:slices.Index(all, "schema_pg_018_runs.sql")]
			Must(t, MigratePG(ctx, url))
			conn, err := openPGDB(url)
			Must(t, err)
			defer conn.Close()
			pgApplyFile(t, conn, "schema_pg_018_runs.sql")
			// the seeding reads tasks with the current code
			pgApplyFile(t, conn, "schema_pg_019_assignee.sql")
			pgApplyFile(t, conn, "schema_pg_022_git.sql")
			pgApplyFile(t, conn, "schema_pg_023_github.sql")
			pgApplyFile(t, conn, "schema_pg_025_author.sql")
			pgApplyFile(t, conn, "schema_pg_026_simple_mode.sql")
			pgApplyFile(t, conn, "schema_pg_027_board_columns.sql")
			pgApplyFile(t, conn, "schema_pg_028_second_step.sql")
			pgApplyFile(t, conn, "schema_pg_035_custom_fields.sql")
			pgApplyFile(t, conn, "schema_pg_036_field_config.sql")
			pgApplyFile(t, conn, "schema_pg_037_dictionaries.sql")
			pgApplyFile(t, conn, "schema_pg_038_issue_types.sql")
			pgApplyFile(t, conn, "schema_pg_039_user_lang.sql")
			s, err := OpenPG(url, time.Hour)
			Must(t, err)
			var task int64
			if used {
				task = seedOldLaunch(t, s)
			} else {
				settle(t, s, false)
			}
			Must(t, s.Close())
			PgMigrations = all

			for start := range 2 {
				Must(t, MigratePG(ctx, url))
				s, err = OpenPG(url, time.Hour)
				Must(t, err)
				if used && start == 0 {
					checkLaunchReset(t, s, task)
				} else {
					settle(t, s, false)
				}
				Must(t, s.Close())
			}
		})
	}
}
