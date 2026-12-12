package store

import (
	"path/filepath"
	"testing"
)

func TestMigration18StartDate(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v17.db")
	db := MigrateTo(t, path, 17)
	db.Close()
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v17 → v18: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v17-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
}
