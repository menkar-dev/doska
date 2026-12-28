//go:build !pg && !ui

package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

var launchTables = []string{"launch_projects", "runners", "runner_projects", "launch_people", "launch_home", "agent_runs"}

func TestUpgradeToLaunch(t *testing.T) {
	for _, from := range []int{39, 40, 41, 42} {
		for _, withRuns := range []bool{false, true} {
			t.Run(fmt.Sprintf("from=%d runs=%v", from, withRuns), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "board.db")
				s, err := OpenStore(path, time.Hour)
				Must(t, err)
				MustExec(t, s.DB, `INSERT INTO runners(name, prefix, hash, created_by, created_at) VALUES ('pc', 'p1', 'h', 'owner', '2026-01-01T00:00:00Z')`)
				if from < 42 {
					MustExec(t, s.DB, `DROP TABLE task_imports`)
				}
				if from < 41 {
					MustExec(t, s.DB, `ALTER TABLE tasks DROP COLUMN next_sprint`)
				}
				if !withRuns {
					for i := len(launchTables) - 1; i >= 0; i-- {
						MustExec(t, s.DB, `DROP TABLE `+launchTables[i])
					}
				}
				MustExec(t, s.DB, fmt.Sprintf(`PRAGMA user_version = %d`, from))
				Must(t, s.Close())

				s, err = OpenStore(path, time.Hour)
				Must(t, err)
				defer s.Close()
				for _, table := range append([]string{"task_imports"}, launchTables...) {
					var n int
					Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM `+table).Scan(&n))
					if table == "runners" && withRuns && n != 1 {
						t.Fatalf("runners: %d rows, the old one is lost", n)
					}
				}
				var n int
				Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name = 'next_sprint'`).Scan(&n))
				if n != 1 {
					t.Fatal("tasks.next_sprint is missing")
				}
			})
		}
	}
}

func TestUpgradeResetsOldLaunch(t *testing.T) {
	for _, used := range []bool{true, false} {
		t.Run(fmt.Sprintf("used=%v", used), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "board.db")
			s, err := OpenStore(path, time.Hour)
			Must(t, err)
			var task int64
			if used {
				task = seedOldLaunch(t, s)
			} else {
				settle(t, s, false)
			}
			MustExec(t, s.DB, `PRAGMA user_version = 42`)
			Must(t, s.Close())

			for start := range 2 {
				s, err = OpenStore(path, time.Hour)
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
