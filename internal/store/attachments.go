package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Вложения: файлы лежат в каталоге под именем — SHA-256 содержимого, в базе — строка с
// метаданными. Файл пишется до записи в базу (tmp + rename): упавшая транзакция оставляет
// только сироту для gc, строки без файла не бывает.

// Files — хранилище содержимого.
type Files struct {
	Dir string
	Max int64 // байт на файл
	// Total — предел на все вложения вместе (разные файлы), байт; 0 — без предела.
	Total int64
	// Keep — сколько хранить файл, на который больше нет строк: не меньше
	// срока резервных копий, иначе восстановленная база не нашла бы файлов.
	Keep time.Duration
	// Oldest — время самого старого суточного снимка базы (Backups.Oldest).
	Oldest func() time.Time
	// pub — публикация файла: от появления под именем содержимого до коммита строки. Откат и
	// уборка ждут её, иначе удалили бы файл, на который ссылается параллельная загрузка.
	// Порядок: pub, затем Store.mu.
	pub sync.Mutex
}

func NewFiles(dir string, max int64, keep time.Duration) (*Files, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &Files{Dir: dir, Max: max, Keep: keep}, nil
}

type Attachment struct {
	ID        int64  `json:"id"`
	TaskID    int64  `json:"task_id"`
	Name      string `json:"name"`
	Mime      string `json:"mime"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
	// Image — безопасная растровая картинка: показывается превью прямо на
	// странице. Остальное (и SVG, и HTML) только скачивается.
	Image bool   `json:"image"`
	URL   string `json:"url"`
}

// inlineImages — что отдаётся inline и годится в превью. SVG нет намеренно:
// в нём бывает скрипт.
var inlineImages = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

const attachCols = `id, task_id, name, mime, size, sha256, author, created_at`

func scanAttachments(ctx context.Context, q Querier, where string, args ...any) ([]*Attachment, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+attachCols+` FROM attachments WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Attachment{}
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.TaskID, &a.Name, &a.Mime, &a.Size, &a.SHA256, &a.Author, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.Image = inlineImages[a.Mime]
		a.URL = fmt.Sprintf("/api/v1/attachments/%d/raw", a.ID)
		out = append(out, &a)
	}
	return out, rows.Err()
}

func (s *Store) Attachments(ctx context.Context, taskID int64) ([]*Attachment, error) {
	if err := s.CanSeeTask(ctx, taskID); err != nil {
		return nil, err
	}
	if _, err := s.Get(ctx, taskID); err != nil {
		return nil, err
	}
	return scanAttachments(ctx, s.DB, "task_id = ?", taskID)
}

func (s *Store) Attachment(ctx context.Context, id int64) (*Attachment, error) {
	if err := s.seeVia(ctx, "attachments", id); err != nil {
		return nil, err
	}
	as, err := scanAttachments(ctx, s.DB, "id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(as) == 0 {
		return nil, i18n.NotFound("err.nf.attachment", id)
	}
	return as[0], nil
}

// staged — загруженное содержимое во временном файле, ещё не под своим именем.
type staged struct {
	tmp  string
	sum  string
	size int64
	head []byte
}

// put пишет содержимое во временный файл каталога и считает хэш и размер; начало остаётся для определения
// типа. Читает не больше Max+1 байт: годится ли размер — решает internal/issue.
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

// publish ставит содержимое под его имя (вызывать под pub). Файл уже есть — содержимое то же
// (имя — хэш): только освежаем время, от него считается срок уборки.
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

// HumanSize — размер для сообщений.
func HumanSize(n int64) string { return issue.HumanSize(n) }

// Open — содержимое вложения.
func (f *Files) Open(a *Attachment) (*os.File, error) {
	if len(a.SHA256) != 64 || strings.Trim(a.SHA256, "0123456789abcdef") != "" {
		return nil, fmt.Errorf("corrupted hash of attachment #%d", a.ID)
	}
	return os.Open(filepath.Join(f.Dir, a.SHA256))
}

var ErrNoFiles = issue.ErrNoFiles

// usedBytes — сколько занимают вложения: разные файлы по строкам.
func usedBytes(ctx context.Context, q Querier) (int64, error) {
	var used int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM (SELECT MAX(size) AS size FROM attachments GROUP BY sha256)`).Scan(&used)
	return used, err
}

// keptNote — сколько ещё лежит файлов без строк (их держат снимки базы до
// ротации): в квоту они не входят, но место на диске занимают.
func (f *Files) keptNote(ctx context.Context, q Querier) string {
	rows, err := q.QueryContext(ctx, `SELECT sha256 FROM attachment_orphans`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var n int
	var total int64
	for rows.Next() {
		var h string
		if rows.Scan(&h) != nil || !contentName.MatchString(h) {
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
	return fmt.Sprintf("; another %s in %d files of deleted attachments await snapshot rotation", HumanSize(total), n)
}

// AttachPerTask — сколько вложений может быть у задачи.
const AttachPerTask = issue.AttachPerTask

// contentName — имя файла содержимого: SHA-256 в hex. Уборка трогает только
// такие файлы и свои недописанные .upload-*: чужое в каталоге не её дело.
var contentName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// keep — сколько держать файл без строки: не меньше Keep и не меньше возраста самого старого
// суточного снимка, чтобы восстановленная база нашла свои файлы.
func (f *Files) keep() time.Duration {
	k := f.Keep
	if f.Oldest != nil {
		if o := f.Oldest(); !o.IsZero() {
			if d := time.Since(o) + 24*time.Hour; d > k {
				k = d
			}
		}
	}
	return k
}

// GCFiles удаляет файлы без строк старше keep() (от последнего изменения или удаления
// вложения): база, восстановленная из старого снимка, не сотрёт файлы моложе срока.
// Недописанные загрузки (.upload-*) уходят через grace.
func (s *Store) GCFiles(ctx context.Context, grace time.Duration) (int, error) {
	if s.Files == nil {
		return 0, nil
	}
	s.Files.pub.Lock() // не между появлением файла и строкой на него
	defer s.Files.pub.Unlock()
	used := map[string]bool{}
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT sha256 FROM attachments`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return 0, err
		}
		used[h] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	orphanSince := map[string]time.Time{}
	rows, err = s.DB.QueryContext(ctx, `SELECT sha256, since FROM attachment_orphans`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var h, since string
		if err := rows.Scan(&h, &since); err != nil {
			rows.Close()
			return 0, err
		}
		at, _ := time.Parse(TimeLayout, since)
		orphanSince[h] = at
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	ents, err := os.ReadDir(s.Files.Dir)
	if err != nil {
		return 0, err
	}
	keep := s.Files.keep()
	n := 0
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
			if since, ok := orphanSince[name]; ok && time.Since(since) < age {
				age = time.Since(since)
			}
			if age < keep || age < grace {
				continue
			}
		default:
			continue
		}
		if os.Remove(filepath.Join(s.Files.Dir, name)) == nil {
			n++
			s.mu.Lock()
			s.DB.ExecContext(ctx, `DELETE FROM attachment_orphans WHERE sha256 = ?`, name)
			s.mu.Unlock()
		}
	}
	return n, nil
}

// CheckAttachDir — каталог вложений не совпадает с каталогом базы или копий и
// не содержит их: уборка и снимки не должны видеть чужие файлы.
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

// linkSnapshot кладёт файлы снимка snap жёсткими ссылками в dst (на другом томе — копией):
// файлы содержимого не меняются никогда.
func (f *Files) linkSnapshot(ctx context.Context, snap, dst string) (int, []string, error) {
	db, err := sql.Open("sqlite", "file:"+snap+"?mode=ro")
	if err != nil {
		return 0, nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT sha256 FROM attachments`)
	if err != nil {
		return 0, nil, err
	}
	var sums []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return 0, nil, err
		}
		sums = append(sums, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	if err := os.MkdirAll(dst, 0o750); err != nil {
		return 0, nil, err
	}
	n := 0
	var missing []string
	for _, h := range sums {
		if !contentName.MatchString(h) {
			continue
		}
		src, to := filepath.Join(f.Dir, h), filepath.Join(dst, h)
		if err := os.Link(src, to); err != nil {
			if os.IsNotExist(err) {
				missing = append(missing, h)
				continue
			}
			if err := copyFile(src, to); err != nil {
				if os.IsNotExist(err) {
					missing = append(missing, h)
					continue
				}
				return n, missing, err
			}
		}
		n++
	}
	return n, missing, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}
