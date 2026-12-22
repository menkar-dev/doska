package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// `doska -snapshot` снимает копию рядом с открытой базой работающего сервиса без токена: так её берёт deploy.sh в
// любом режиме общего токена.
func TestSnapshotFlag(t *testing.T) {
	if os.Getenv("TASKBOARD_TEST_SNAPSHOT_CHILD") == "1" {
		os.Args = []string{"doska", "-snapshot"}
		Main()
		return
	}
	dir := t.TempDir()
	db := filepath.Join(dir, "taskboard.db")
	st, err := store.OpenStore(db, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSnapshotFlag$")
	cmd.Env = append(os.Environ(), "TASKBOARD_TEST_SNAPSHOT_CHILD=1", "TASKBOARD_TOKEN=test-token-0123456789",
		"TASKBOARD_SHARED_TOKEN_MODE=off", "LISTEN_ADDR=127.0.0.1:0", "DB_PATH="+db, "BACKUP_DIR=", "ATTACH_DIR=", "DATABASE_URL=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("-snapshot: %v; %s", err, out)
	}
	if got, _ := filepath.Glob(filepath.Join(dir, "backups", "taskboard-*.db")); len(got) != 1 {
		t.Fatalf("снимков: %v", got)
	}
}
