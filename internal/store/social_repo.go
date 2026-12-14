package store

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// Репозиторий вложений: читает и пишет строки, решений в нём нет — они в internal/issue (attach.go).
// Репозитории связей, журнала и учёта времени — в links.go, entry_repo.go и worklog_repo.go.

// AttachRepo — порт сценариев вложений.
func (s *Store) AttachRepo() issue.AttachRepo { return attachRepo{s} }

type attachRepo struct{ s *Store }

func (r attachRepo) CheckWrite(ctx context.Context, task int64) error {
	return r.s.canWriteTask(ctx, task)
}

func (r attachRepo) CheckWriteAttachment(ctx context.Context, id int64) error {
	return r.s.writeVia(ctx, "attachments", id)
}

func (r attachRepo) Limits() (issue.AttachLimits, bool) {
	if r.s.Files == nil {
		return issue.AttachLimits{}, false
	}
	return issue.AttachLimits{Max: r.s.Files.Max, Total: r.s.Files.Total}, true
}

func (r attachRepo) CheckProjectWritable(ctx context.Context, task int64) error {
	t, err := r.s.Get(ctx, task)
	if err != nil {
		return err
	}
	return newIssueTx(r.s, nil).ProjectWritable(ctx, t.Project)
}

func (r attachRepo) Stage(body io.Reader) (*issue.Upload, error) {
	st, err := r.s.Files.put(body)
	if err != nil {
		return nil, err
	}
	return &issue.Upload{Sum: st.sum, Size: st.size, Head: st.head, Handle: st}, nil
}

func (r attachRepo) Discard(u *issue.Upload) { os.Remove(u.Handle.(*staged).tmp) }

func (r attachRepo) Publish(u *issue.Upload) (bool, func(), error) {
	r.s.Files.pub.Lock()
	created, err := r.s.Files.publish(u.Handle.(*staged))
	if err != nil {
		r.s.Files.pub.Unlock()
		return false, nil, err
	}
	return created, r.s.Files.pub.Unlock, nil
}

// Уборка файлов идёт и после отмены запроса: клиент мог закрыть вкладку, а файл остался бы до суточной.
func (r attachRepo) DropUnused(ctx context.Context, sum string) {
	r.s.dropUnusedLocked(context.WithoutCancel(ctx), sum)
}

func (r attachRepo) Reclaim(ctx context.Context) { r.s.GCFiles(context.WithoutCancel(ctx), time.Hour) }

func (r attachRepo) Write(ctx context.Context, fn func(issue.AttachTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(socialUnit{newIssueTx(r.s, tx)}) })
}

// socialUnit — единица работы вложений; Emit, Stamp, Touch и ProjectWritable берёт у issueTx.
type socialUnit struct{ issueTx }

func (u socialUnit) ProjectOfTask(ctx context.Context, task int64) (string, bool, error) {
	var p string
	err := u.tx.QueryRowContext(ctx, `SELECT COALESCE(project, '') FROM tasks WHERE id = ?`, task).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return p, err == nil, err
}

func (u socialUnit) HasContent(ctx context.Context, sum string) (bool, error) {
	var known bool
	err := u.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM attachments WHERE sha256 = ?)`, sum).Scan(&known)
	return known, err
}

func (u socialUnit) UsedBytes(ctx context.Context) (int64, error) { return usedBytes(ctx, u.tx) }

func (u socialUnit) KeptNote(ctx context.Context) string { return u.s.Files.keptNote(ctx, u.tx) }

func (u socialUnit) CountAttachments(ctx context.Context, task int64) (int, error) {
	var n int
	err := u.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachments WHERE task_id = ?`, task).Scan(&n)
	return n, err
}

func (u socialUnit) InsertAttachment(ctx context.Context, task int64, name, mime string, size int64, sum, author string) (int64, error) {
	return InsertID(ctx, u.tx, `INSERT INTO attachments(task_id, name, mime, size, sha256, author, created_at) VALUES (?,?,?,?,?,?,?)`,
		task, name, mime, size, sum, author, u.s.Stamp())
}

func (u socialUnit) Attachment(ctx context.Context, id int64) (issue.AttachRow, bool, error) {
	as, err := scanAttachments(ctx, u.tx, "id = ?", id)
	if err != nil || len(as) == 0 {
		return issue.AttachRow{}, false, err
	}
	a := as[0]
	return issue.AttachRow{ID: a.ID, Task: a.TaskID, Name: a.Name, Author: a.Author}, true, nil
}

func (u socialUnit) DeleteAttachment(ctx context.Context, id int64) error {
	_, err := u.tx.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, id)
	return err
}

// dropUnusedLocked — удалить файл, если на него нет строки (отказ после записи файла). Вызывать под Files.pub.
func (s *Store) dropUnusedLocked(ctx context.Context, sum string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	if s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachments WHERE sha256 = ?`, sum).Scan(&n) == nil && n == 0 {
		os.Remove(filepath.Join(s.Files.Dir, sum))
	}
}
