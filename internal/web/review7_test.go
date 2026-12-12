package web

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// S3: повторная загрузка того же содержимого не пишет файл заново, но
// освежает его время — уборка считает срок от него.
func TestRepublishTouchesExistingFile(t *testing.T) {
	s, srv := filesStore(t, 1<<20)
	id := store.Mk(t, s, "x")
	body := []byte("одно и то же содержимое")
	upload(t, srv, id, "a.txt", body, "claude-a", 201)
	ents, err := os.ReadDir(s.Files.Dir)
	if err != nil {
		t.Fatal(err)
	}
	var file string
	for _, e := range ents {
		if len(e.Name()) == 64 {
			file = filepath.Join(s.Files.Dir, e.Name())
		}
	}
	if file == "" {
		t.Fatal("файла содержимого нет")
	}
	old := time.Now().Add(-72 * time.Hour)
	store.Must(t, os.Chtimes(file, old, old))
	upload(t, srv, id, "b.txt", body, "claude-a", 201)
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(st.ModTime()) > time.Minute {
		t.Fatalf("время файла не освежено: %v", st.ModTime())
	}
	if n := filesIn(t, s.Files.Dir); n != 1 {
		t.Fatalf("одинаковое содержимое — один файл, а их %d", n)
	}
}
