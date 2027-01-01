package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// release012 leaves the database as 0.12.0 had it.
func release012(t *testing.T) string {
	t.Helper()
	url, all := newPgURL(t), PgMigrations
	PgMigrations = nil
	defer func() { PgMigrations = all }()
	Must(t, MigratePG(context.Background(), url))
	return url
}

func TestUpdateFrom0120KeepsTheBoard(t *testing.T) {
	ctx := context.Background()
	url := release012(t)
	db, err := openPGDB(url)
	Must(t, err)
	defer db.Close()
	MustExec(t, db, `UPDATE workflow_statuses SET label = 'Ready' WHERE workflow_id = 1 AND category = 'done'`)
	MustExec(t, db, `DELETE FROM workflow_transitions WHERE workflow_id = 1 AND to_key = 'cancelled'`)
	MustExec(t, db, `INSERT INTO users(username, name, author, created_at) VALUES ('ann', 'Ann', 'ann', now())`)
	before := stdDump(t, db)
	if _, err := OpenPG(url, time.Hour); !errors.Is(err, ErrSchemaBehind) {
		t.Fatalf("opened before the migration: %v", err)
	}

	Must(t, MigratePG(ctx, url))
	Must(t, MigratePG(ctx, url))
	if got := stdDump(t, db); got != before {
		t.Errorf("the process changed:\n%s\nwas:\n%s", got, before)
	}
	var lang, name string
	Must(t, db.QueryRow(`SELECT name, lang FROM users WHERE username = 'ann'`).Scan(&name, &lang))
	if name != "Ann" || lang != "" {
		t.Errorf("the person: %q, language %q", name, lang)
	}
	s, err := OpenPG(url, time.Hour)
	Must(t, err)
	s.Close()
}

func TestBoardBefore0120IsRefusedUntouched(t *testing.T) {
	ctx := context.Background()
	url := release012(t)
	db, err := openPGDB(url)
	Must(t, err)
	defer db.Close()
	for _, versions := range []string{`version >= 47`, `version > 0`} {
		MustExec(t, db, `DELETE FROM schema_version WHERE `+versions)
		if versions == `version >= 47` {
			MustExec(t, db, `INSERT INTO schema_version(version) VALUES (46)`)
		}
		before := stdDump(t, db)
		if err := MigratePG(ctx, url); !errors.Is(err, ErrTooOldSchema) {
			t.Errorf("%s: %v", versions, err)
		}
		if got := stdDump(t, db); got != before {
			t.Errorf("%s: the board changed", versions)
		}
	}
}

func TestNewBoardCutShortStartsAgain(t *testing.T) {
	PresentStandard(t)
	ctx, url := context.Background(), newPgURL(t)
	was := standardWorkflowJSON
	standardWorkflowJSON = []byte("{")
	err := MigratePG(ctx, url)
	standardWorkflowJSON = was
	if err == nil {
		t.Fatal("a broken process was accepted")
	}
	db, err := openPGDB(url)
	Must(t, err)
	defer db.Close()
	var left bool
	Must(t, db.QueryRow(`SELECT to_regclass('public.tasks') IS NOT NULL`).Scan(&left))
	if left {
		t.Fatal("half of a board stayed")
	}
	Must(t, MigratePG(ctx, url))
	if got := stdDump(t, db); got != presentStandard {
		t.Fatalf("got:\n%s", got)
	}
	var shared, demo string
	Must(t, db.QueryRow(`SELECT config::text, (SELECT state FROM demo_state) FROM fields WHERE key = 'shared_default'`).Scan(&shared, &demo))
	if shared != `"off"` || demo != "pending" {
		t.Errorf("shared token %s, demo %s", shared, demo)
	}
}

// A column added to sprint_rows needs the view recreated.
func TestViewSprintsHasEveryColumnAndNoDraft(t *testing.T) {
	s := NewTestStore(t)
	MustExec(t, s.DB, `INSERT INTO sprints(name, created_at) VALUES ('s', now())`)
	var lacks bool
	Must(t, s.DB.QueryRow(`SELECT EXISTS (SELECT attname FROM pg_attribute WHERE attrelid = 'sprint_rows'::regclass AND attnum > 0 AND NOT attisdropped
		EXCEPT SELECT attname FROM pg_attribute WHERE attrelid = 'sprints'::regclass AND attnum > 0)`).Scan(&lacks))
	if lacks {
		t.Error("the view sprints lacks a column of sprint_rows")
	}
	if _, err := s.DB.Exec(`UPDATE sprints SET name = '', state = 'draft'`); err == nil {
		t.Error("a sprint became a draft through the view")
	}
}
