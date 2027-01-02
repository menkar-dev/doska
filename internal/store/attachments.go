package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/demo"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// The file is written before the row, so a failed transaction leaves only an orphan for the GC.

type Files struct {
	Dir string
	Max int64
	// Total limits the bytes of all distinct files, 0 for no limit.
	Total int64
	// Keep is how long a file without rows stays. It must cover the age of database backups.
	Keep time.Duration
	// pub guards publishing a file up to the commit of its row, so that rollback and GC cannot delete it.
	// Lock order: pub, then Store.mu.
	pub sync.Mutex
}

func NewFiles(dir string, max int64, keep time.Duration) (*Files, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &Files{Dir: dir, Max: max, Keep: keep}, nil
}

type staged struct {
	tmp  string
	sum  string
	size int64
	head []byte
}

// reads at most Max+1 bytes, internal/issue judges the size
func (f *Files) put(r io.Reader) (st *staged, err error) {
	tmp, err := os.CreateTemp(f.Dir, ".upload-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()
	var size int64
	h := sha256.New()
	head := make([]byte, 0, 512)
	buf := make([]byte, 32<<10)
	lim := io.LimitReader(r, f.Max+1)
	for {
		n, rerr := lim.Read(buf)
		if n > 0 {
			if len(head) < 512 {
				head = append(head, buf[:min(n, 512-len(head))]...)
			}
			h.Write(buf[:n])
			if _, err := tmp.Write(buf[:n]); err != nil {
				tmp.Close()
				return nil, err
			}
			size += int64(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			tmp.Close()
			return nil, i18n.Invalid("err.attach.read", rerr)
		}
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	return &staged{tmp: tmp.Name(), sum: hex.EncodeToString(h.Sum(nil)), size: size, head: head}, nil
}

// publish moves the content under its hash name (call under pub). An existing file only gets a fresh mtime,
// which the GC counts from.
func (f *Files) publish(st *staged) (created bool, err error) {
	final := filepath.Join(f.Dir, st.sum)
	if _, err := os.Stat(final); err == nil {
		os.Remove(st.tmp)
		now := time.Now()
		return false, os.Chtimes(final, now, now)
	}
	if err := os.Rename(st.tmp, final); err != nil {
		os.Remove(st.tmp)
		return false, err
	}
	return true, nil
}

func HumanSize(n int64) string { return issue.HumanSize(n) }

func (f *Files) Open(a *issue.Attachment) (*os.File, error) {
	if len(a.SHA256) != 64 || strings.Trim(a.SHA256, "0123456789abcdef") != "" {
		return nil, fmt.Errorf("corrupted hash of attachment #%d", a.ID)
	}
	return os.Open(filepath.Join(f.Dir, a.SHA256))
}

var ErrNoFiles = issue.ErrNoFiles

// files without rows are kept for the backups: outside the quota, but they take disk space
func (f *Files) keptNote(ctx context.Context, q Querier) string {
	var n int
	var total int64
	for _, h := range orphanHashes(ctx, q) {
		if !contentName.MatchString(h) {
			continue
		}
		if fi, err := os.Stat(filepath.Join(f.Dir, h)); err == nil {
			n++
			total += fi.Size()
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("; another %s in %d files of deleted attachments await the end of their term", HumanSize(total), n)
}

const AttachPerTask = issue.AttachPerTask

// The GC touches only these names (SHA-256 hex) and its own .upload-* files.
var contentName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// A database restored from an old copy must not lose files younger than Keep.
func (s *Store) GCFiles(ctx context.Context, grace time.Duration) (int, error) {
	if s.Files == nil {
		return 0, nil
	}
	s.Files.pub.Lock() // not between a file appearing and its row
	defer s.Files.pub.Unlock()
	sums, err := usedHashes(ctx, s.DB)
	if err != nil {
		return 0, err
	}
	used := map[string]bool{}
	for _, h := range sums {
		used[h] = true
	}
	orphanSince, err := orphanSinceMap(ctx, s.DB)
	if err != nil {
		return 0, err
	}
	ents, err := os.ReadDir(s.Files.Dir)
	if err != nil {
		return 0, err
	}
	keep := s.Files.Keep
	// An empty or foreign database knows no files but the demo's and cannot judge which are extra.
	own := func(h string) bool { return !demo.Builtin(h) }
	unknown := !slices.ContainsFunc(sums, own) && !slices.ContainsFunc(slices.Collect(maps.Keys(orphanSince)), own)
	// After a restore, newer files look ownerless and get the usual term.
	at, err := runRepo{q: s.DB}.RestoredAt(ctx)
	if err != nil {
		return 0, err
	}
	restored, _ := time.Parse(TimeLayout, at)
	hold := at != "" && time.Since(restored) < keep
	n, spared := 0, 0
	for _, e := range ents {
		name := e.Name()
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		age := time.Since(info.ModTime())
		switch {
		case strings.HasPrefix(name, ".upload-"):
			if age < grace {
				continue
			}
		case contentName.MatchString(name) && !used[name]:
			if unknown || hold {
				spared++
				continue
			}
			since, ok := orphanSince[name]
			if !ok { // the term starts at this sighting, as the file time does not tell when it lost its owner
				if err := noteOrphan(ctx, s.DB, name); err != nil {
					return n, err
				}
				continue
			}
			age = min(age, time.Since(since))
			if age < keep || age < grace {
				continue
			}
		default:
			continue
		}
		if os.Remove(filepath.Join(s.Files.Dir, name)) == nil {
			n++
			s.mu.Lock()
			forgetOrphan(ctx, s.DB, name)
			s.mu.Unlock()
		}
	}
	switch {
	case spared > 0 && unknown:
		log.Printf("уборка вложений пропущена: в базе нет ни одного вложения (демо не в счёт), а файлов в каталоге %d — они не тронуты; "+
			"проверьте DATA_DIR/DATABASE_URL или восстановите базу из копии", spared)
	case spared > 0:
		log.Printf("уборка вложений отложена: база восстановлена из копии %s, файлов без записи %d держатся ещё %s",
			at, spared, (keep - time.Since(restored)).Round(time.Hour))
	}
	return n, nil
}

// CheckAttachDir refuses a directory that overlaps the data ones: the GC must not see other files.
func CheckAttachDir(attach string, others ...string) error {
	a, err := filepath.Abs(attach)
	if err != nil {
		return err
	}
	for _, o := range others {
		b, err := filepath.Abs(o)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(a, b)
		if err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))) {
			return fmt.Errorf("ATTACH_DIR=%s coincides with %s or contains it — a separate directory is required (attachments/ next to the database by default)", attach, o)
		}
	}
	return nil
}

type attachFiles struct{ s *Store }

var _ issue.AttachFiles = attachFiles{}

// AttachFiles is the content file store. Attachments are off when Files is nil.
func (s *Store) AttachFiles() issue.AttachFiles { return attachFiles{s} }

func (f attachFiles) Limits() (issue.AttachLimits, bool) {
	if f.s.Files == nil {
		return issue.AttachLimits{}, false
	}
	return issue.AttachLimits{Max: f.s.Files.Max, Total: f.s.Files.Total}, true
}

func (f attachFiles) Stage(body io.Reader) (*issue.Upload, error) {
	st, err := f.s.Files.put(body)
	if err != nil {
		return nil, err
	}
	return &issue.Upload{Sum: st.sum, Size: st.size, Head: st.head, Handle: st}, nil
}

func (f attachFiles) Discard(u *issue.Upload) { os.Remove(u.Handle.(*staged).tmp) }

func (f attachFiles) Publish(u *issue.Upload) (bool, func(), error) {
	f.s.Files.pub.Lock()
	created, err := f.s.Files.publish(u.Handle.(*staged))
	if err != nil {
		f.s.Files.pub.Unlock()
		return false, nil, err
	}
	return created, f.s.Files.pub.Unlock, nil
}

// The client may have gone, and the file must not wait for the daily GC.
func (f attachFiles) DropUnused(ctx context.Context, sum string) {
	f.s.dropUnusedLocked(context.WithoutCancel(ctx), sum)
}

func (f attachFiles) Reclaim(ctx context.Context) { f.s.GCFiles(context.WithoutCancel(ctx), time.Hour) }

func (f attachFiles) Open(a *issue.Attachment) (io.ReadCloser, error) {
	if f.s.Files == nil {
		return nil, ErrNoFiles
	}
	r, err := f.s.Files.Open(a)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// dropUnusedLocked deletes a file that no row refers to. Call under Files.pub.
func (s *Store) dropUnusedLocked(ctx context.Context, sum string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n, ok := contentRefs(ctx, s.DB, sum); ok && n == 0 {
		os.Remove(filepath.Join(s.Files.Dir, sum))
	}
}
