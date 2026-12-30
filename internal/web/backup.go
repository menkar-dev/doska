package web

import (
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// pgbackup and pgoffsite write the Unix time of the last daily dump into a file each; the board sees nothing else of
// the copies.
const (
	backupLateAfter = 26 * time.Hour
	backupGrace     = time.Hour // a first start: no dump yet
	backupReread    = time.Minute
	backupSkew      = 5 * time.Minute
)

type backupWatch struct {
	path    string
	now     func() time.Time
	started time.Time

	mu     sync.Mutex
	readAt time.Time
	last   time.Time
	// the second place holds copies of another key: nothing goes there
	otherKey bool
}

// an empty path turns the check off
func newBackupWatch(path string, now func() time.Time) *backupWatch {
	if path == "" {
		return nil
	}
	if now == nil {
		now = time.Now
	}
	return &backupWatch{path: path, now: now, started: now()}
}

// last is zero when no copy is known
func (b *backupWatch) state() (last time.Time, late bool) {
	if b == nil {
		return time.Time{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if age := now.Sub(b.readAt); age >= backupReread || age < 0 {
		b.readAt = now
		b.last, b.otherKey = readBackupState(b.path)
	}
	if b.otherKey {
		return time.Time{}, true
	}
	// a time ahead of the clock would stay fresh for ever
	if b.last.IsZero() || b.last.After(now.Add(backupSkew)) {
		return time.Time{}, now.Sub(b.started) >= backupGrace
	}
	return b.last, now.Sub(b.last) > backupLateAfter
}

// the file holds a Unix time, or "key"
func readBackupState(path string) (time.Time, bool) {
	// opening a pipe would block
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return time.Time{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 32))
	if err != nil {
		return time.Time{}, false
	}
	text := strings.TrimSpace(string(raw))
	if text == "key" {
		return time.Time{}, true
	}
	sec, err := strconv.ParseInt(text, 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), false
}
