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
		b.readAt, b.last = now, readBackupTime(b.path)
	}
	// a time ahead of the clock would stay fresh for ever
	if b.last.IsZero() || b.last.After(now.Add(backupSkew)) {
		return time.Time{}, now.Sub(b.started) >= backupGrace
	}
	return b.last, now.Sub(b.last) > backupLateAfter
}

func readBackupTime(path string) time.Time {
	// opening a pipe would block
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return time.Time{}
	}
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 32))
	if err != nil {
		return time.Time{}
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}
