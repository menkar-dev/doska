package store

import (
	"path/filepath"
	"testing"
)

func TestMigration15Attachments(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v14.db")
	db := MigrateTo(t, path, 14)
	db.Close()
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v14 → v15: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v14-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
	if _, err := s.DB.Exec(`SELECT id, sha256 FROM attachments LIMIT 0`); err != nil {
		t.Fatal(err)
	}
}
