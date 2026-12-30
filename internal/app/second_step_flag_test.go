package app

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

func TestResetSecondStepCommand(t *testing.T) {
	if url := os.Getenv("TASKBOARD_TEST_RESET_CHILD"); url != "" {
		os.Args = []string{"doska", "-reset-second-step", "owner"}
		Main()
		return
	}
	raw := store.PgAdminURL(t)
	name := store.PgRandName("tb_reset_")
	tpl, admin, err := store.PgTemplate(raw)
	store.Must(t, err)
	_, err = admin.Exec(`CREATE DATABASE ` + name + ` TEMPLATE ` + tpl)
	store.Must(t, err)
	t.Cleanup(func() { admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`) })
	url := store.PgDBURL(raw, name)
	st, err := store.OpenPG(url, time.Hour)
	store.Must(t, err)
	defer st.Close()
	ctx := context.Background()
	owner, _, err := st.UserRepo().OwnerRow(ctx)
	store.Must(t, err)
	store.Must(t, st.UserUnits().Write(ctx, func(w issue.UserUnit) error {
		tx := w.SecondStepTx()
		if _, err := tx.PutPendingSecret(ctx, owner.ID, "sealed"); err != nil {
			return err
		}
		_, err := tx.EnableSecondStep(ctx, owner.ID, "sealed", 1)
		return err
	}))

	cmd := exec.Command(os.Args[0], "-test.run=^TestResetSecondStepCommand$")
	cmd.Env = append(os.Environ(), "TASKBOARD_TEST_RESET_CHILD="+url, "DATABASE_URL="+url, "DATABASE_PASSWORD_FILE=",
		"DB_PATH="+t.TempDir()+"/taskboard.db", "TASKBOARD_TOKEN=", "TASKBOARD_ISSUE_SECRET=", "LISTEN_ADDR=127.0.0.1:0")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "the second step of owner is off") {
		t.Fatalf("%v: %s", err, out)
	}
	on, err := issue.SecondStepOn(ctx, st.SecondStepRepo(), owner.ID)
	store.Must(t, err)
	var audited int
	store.Must(t, st.DB.QueryRow(`SELECT COUNT(*) FROM audit WHERE key = 'au.second_reset' AND author = 'server'`).Scan(&audited))
	if on || audited != 1 {
		t.Fatalf("on %v, audit entries %d", on, audited)
	}
}
