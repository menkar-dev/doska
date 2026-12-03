package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Вложения (Э3.1): файлы лежат в каталоге (ATTACH_DIR, в контейнере — том
// /data/attachments) под именем — SHA-256 содержимого, в базе — строка с
// именем, типом, размером и автором. Одинаковые файлы хранятся один раз.
// Файл пишется до записи в базу (tmp + rename), поэтому упавшая транзакция
// оставляет только сироту, которую подберёт gc; строки без файла не бывает.

// Files — хранилище содержимого.
type Files struct {
	Dir string
	Max int64 // байт на файл
	// Total — предел на все вложения вместе (разные файлы), байт; 0 — без предела.
	Total int64
	// Keep — сколько хранить файл, на который больше нет строк: не меньше
	// срока резервных копий, иначе восстановленная база не нашла бы файлов.
	Keep time.Duration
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

func scanAttachments(q querier, where string, args ...any) ([]*Attachment, error) {
	rows, err := q.Query(`SELECT `+attachCols+` FROM attachments WHERE `+where+` ORDER BY id`, args...)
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
		a.URL = fmt.Sprintf("/api/attachments/%d/raw", a.ID)
		out = append(out, &a)
	}
	return out, rows.Err()
}

func (s *Store) Attachments(ctx context.Context, taskID int64) ([]*Attachment, error) {
	if _, err := s.Get(ctx, taskID); err != nil {
		return nil, err
	}
	return scanAttachments(s.db, "task_id = ?", taskID)
}

func (s *Store) Attachment(ctx context.Context, id int64) (*Attachment, error) {
	as, err := scanAttachments(s.db, "id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(as) == 0 {
		return nil, notFound("вложение #%d", id)
	}
	return as[0], nil
}

// checkFileName — имя для показа и для Content-Disposition: без путей,
// управляющих символов и кавычек.
func checkFileName(v string) (string, error) {
	v = strings.TrimSpace(filepath.Base(strings.ReplaceAll(v, `\`, "/")))
	if v == "" || v == "." || v == "/" {
		return "", invalid("у файла нет имени")
	}
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > 200 {
		return "", invalid("имя файла: UTF-8, до 200 символов")
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f || r == '"' {
			return "", invalid("имя файла с управляющими символами или кавычками")
		}
	}
	return v, nil
}

// put кладёт содержимое в каталог и возвращает хэш, размер и тип. Читает не
// больше Max+1 байт: больше — отказ, файл не остаётся.
func (f *Files) put(r io.Reader) (sum string, size int64, mime string, existed bool, err error) {
	tmp, err := os.CreateTemp(f.Dir, ".upload-*")
	if err != nil {
		return "", 0, "", false, err
	}
	defer os.Remove(tmp.Name()) // после rename — no-op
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
				return "", 0, "", false, err
			}
			size += int64(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			tmp.Close()
			return "", 0, "", false, invalid("файл не дочитан: %v", rerr)
		}
	}
	if err := tmp.Close(); err != nil {
		return "", 0, "", false, err
	}
	if size > f.Max {
		return "", 0, "", false, invalid("файл больше %s", humanSize(f.Max))
	}
	if size == 0 {
		return "", 0, "", false, invalid("пустой файл")
	}
	sum = hex.EncodeToString(h.Sum(nil))
	if _, err := os.Stat(filepath.Join(f.Dir, sum)); err == nil {
		existed = true
	}
	if err := os.Rename(tmp.Name(), filepath.Join(f.Dir, sum)); err != nil {
		return "", 0, "", false, err
	}
	mime = http.DetectContentType(head)
	if i := strings.IndexByte(mime, ';'); i > 0 && !strings.HasPrefix(mime, "text/") {
		mime = mime[:i]
	}
	return sum, size, mime, existed, nil
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f МБ", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f КБ", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d Б", n)
}

// Open — содержимое вложения.
func (f *Files) Open(a *Attachment) (*os.File, error) {
	if len(a.SHA256) != 64 || strings.Trim(a.SHA256, "0123456789abcdef") != "" {
		return nil, fmt.Errorf("испорченный хэш вложения #%d", a.ID)
	}
	return os.Open(filepath.Join(f.Dir, a.SHA256))
}

func forbidden(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrForbidden}, a...)...)
}

var errNoFiles = invalid("вложения выключены: не задан каталог (ATTACH_DIR)")

// Attach — новое вложение задачи. Задача архивного проекта — только чтение.
func (s *Store) Attach(ctx context.Context, taskID int64, name, author string, r io.Reader) (*Attachment, error) {
	if s.Files == nil {
		return nil, errNoFiles
	}
	name, err := checkFileName(name)
	if err != nil {
		return nil, err
	}
	author = authorOr(author)
	t, err := s.Get(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if err := projectWritable(s.db, t.Project); err != nil {
		return nil, err
	}
	sum, size, mime, existed, err := s.Files.put(r)
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.write(ctx, func(tx *sql.Tx) error {
		if err := projectWritableTask(tx, taskID); err != nil {
			return err
		}
		if s.Files.Total > 0 && !existed {
			var used int64
			if err := tx.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM (SELECT MAX(size) AS size FROM attachments WHERE sha256 <> ? GROUP BY sha256)`, sum).Scan(&used); err != nil {
				return err
			}
			if used+size > s.Files.Total {
				return invalid("место под вложения кончилось: занято %s из %s (ATTACH_TOTAL_MB) — удалите ненужные", humanSize(used), humanSize(s.Files.Total))
			}
		}
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM attachments WHERE task_id = ?`, taskID).Scan(&n); err != nil {
			return err
		}
		if n >= attachPerTask {
			return invalid("у задачи уже %d вложений — это предел; удалите ненужные", n)
		}
		res, err := tx.Exec(`INSERT INTO attachments(task_id, name, mime, size, sha256, author, created_at) VALUES (?,?,?,?,?,?,?)`,
			taskID, name, mime, size, sum, author, s.stamp())
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if _, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, s.stamp(), taskID); err != nil {
			return err
		}
		return s.logTx(tx, taskID, "event", author, fmt.Sprintf("Вложение: «%s» (%s)", name, humanSize(size)))
	})
	if err != nil {
		if !existed {
			s.dropUnused(sum) // наш новый файл без строки — не ждать уборки
		}
		return nil, err
	}
	return s.Attachment(ctx, id)
}

const attachPerTask = 100

// dropUnused — удалить файл, если на него нет строки (отказ после записи файла).
func (s *Store) dropUnused(sum string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	if s.db.QueryRow(`SELECT COUNT(*) FROM attachments WHERE sha256 = ?`, sum).Scan(&n) == nil && n == 0 {
		os.Remove(filepath.Join(s.Files.Dir, sum))
	}
}

// projectWritableTask — проект задачи не в архиве (внутри транзакции).
func projectWritableTask(tx *sql.Tx, taskID int64) error {
	var p string
	err := tx.QueryRow(`SELECT project FROM tasks WHERE id = ?`, taskID).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("задача #%d", taskID)
	}
	if err != nil {
		return err
	}
	return projectWritable(tx, p)
}

// DeleteAttachment — по токену только своё и никогда не владельца
// (anyAuthor — владелец в интерфейсе). Файл уходит, когда на него больше
// никто не ссылается.
func (s *Store) DeleteAttachment(ctx context.Context, id int64, author string, anyAuthor bool) error {
	author = authorOr(author)
	err := s.write(ctx, func(tx *sql.Tx) error {
		as, err := scanAttachments(tx, "id = ?", id)
		if err != nil {
			return err
		}
		if len(as) == 0 {
			return notFound("вложение #%d", id)
		}
		a := as[0]
		if err := projectWritableTask(tx, a.TaskID); err != nil {
			return err
		}
		if !anyAuthor {
			if a.Author == owner {
				return forbidden("вложение «%s» добавил владелец: по токену его не удаляют", a.Name)
			}
			if a.Author != author {
				return forbidden("вложение «%s» добавил %s: удалить его может он сам или владелец", a.Name, a.Author)
			}
		}
		if _, err := tx.Exec(`DELETE FROM attachments WHERE id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, s.stamp(), a.TaskID); err != nil {
			return err
		}
		return s.logTx(tx, a.TaskID, "event", author, fmt.Sprintf("Вложение удалено: «%s»", a.Name))
	})
	if err != nil {
		return err
	}
	s.GCFiles(time.Hour)
	return nil
}

// GCFiles — удалить файлы, на которые нет строк. Удалённые вложения (их
// хэш в attachment_orphans) ждут Files.Keep — срок резервных копий;
// сироты упавших загрузок (строки так и не было) — grace: моложе может быть
// загрузка, чья транзакция ещё идёт.
func (s *Store) GCFiles(grace time.Duration) (int, error) {
	if s.Files == nil {
		return 0, nil
	}
	used := map[string]bool{}
	rows, err := s.db.Query(`SELECT DISTINCT sha256 FROM attachments`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var h string
		rows.Scan(&h)
		used[h] = true
	}
	rows.Close()
	orphanSince := map[string]time.Time{}
	rows, err = s.db.Query(`SELECT sha256, since FROM attachment_orphans`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var h, since string
		rows.Scan(&h, &since)
		at, _ := time.Parse(timeLayout, since)
		orphanSince[h] = at
	}
	rows.Close()
	ents, err := os.ReadDir(s.Files.Dir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range ents {
		if e.IsDir() || used[e.Name()] {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < grace {
			continue
		}
		if since, deleted := orphanSince[e.Name()]; deleted && time.Since(since) < s.Files.Keep {
			continue
		}
		if os.Remove(filepath.Join(s.Files.Dir, e.Name())) == nil {
			n++
			s.mu.Lock()
			s.db.Exec(`DELETE FROM attachment_orphans WHERE sha256 = ?`, e.Name())
			s.mu.Unlock()
		}
	}
	return n, nil
}
