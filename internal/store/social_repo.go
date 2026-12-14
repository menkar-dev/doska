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

// Репозитории комментариев, учёта времени и вложений: читают и пишут строки, решений в них нет — они в
// internal/issue (comments.go, worklog.go, attach.go). Репозиторий связей — в links.go.

// CommentRepo — порт сценариев комментариев над единицей работы хранилища.
func (s *Store) CommentRepo() issue.CommentRepo { return commentRepo{s} }

// WorkRepo — порт сценариев учёта времени.
func (s *Store) WorkRepo() issue.WorkRepo { return workRepo{s} }

// AttachRepo — порт сценариев вложений.
func (s *Store) AttachRepo() issue.AttachRepo { return attachRepo{s} }

type commentRepo struct{ s *Store }

func (r commentRepo) CheckWrite(ctx context.Context, task int64) error {
	return r.s.canWriteTask(ctx, task)
}

func (r commentRepo) CheckWriteEntry(ctx context.Context, entry int64) error {
	return r.s.writeVia(ctx, "entries", entry)
}

func (r commentRepo) RequireAdmin(ctx context.Context) error { return issue.RequireAdmin(IsAdmin(ctx)) }

func (r commentRepo) Write(ctx context.Context, fn func(issue.CommentTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(socialUnit{newIssueTx(r.s, tx)}) })
}

type workRepo struct{ s *Store }

func (r workRepo) Today() string { return r.s.Today() }

func (r workRepo) CheckWrite(ctx context.Context, task int64) error {
	return r.s.canWriteTask(ctx, task)
}

func (r workRepo) CheckWriteWorklog(ctx context.Context, id int64) error {
	return r.s.writeVia(ctx, "worklogs", id)
}

func (r workRepo) Write(ctx context.Context, fn func(issue.WorkTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(socialUnit{newIssueTx(r.s, tx)}) })
}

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

// socialUnit — единица работы комментариев, учёта времени и вложений; Emit, Stamp, Touch и
// ProjectWritable берёт у issueTx.
type socialUnit struct{ issueTx }

func (u socialUnit) Comment(ctx context.Context, id int64) (*issue.Comment, bool, error) {
	e, task, found, err := commentRow(ctx, u.tx, id)
	if err != nil || !found {
		return nil, found, err
	}
	return &issue.Comment{ID: e.ID, Task: task, Kind: e.Kind, Author: e.Author, Text: e.Text, DeletedAt: e.DeletedAt}, true, nil
}

func (u socialUnit) Entry(ctx context.Context, id int64) (any, error) {
	e, _, err := loadComment(ctx, u.tx, id)
	if err != nil {
		return nil, err
	}
	err = u.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entry_revisions WHERE entry_id = ?`, id).Scan(&e.Revisions)
	return e, err
}

func (u socialUnit) TouchAt(ctx context.Context, task int64, at string) (bool, error) {
	res, err := u.tx.ExecContext(ctx, `UPDATE tasks SET updated_at = ? WHERE id = ?`, at, task)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (u socialUnit) AddRevision(ctx context.Context, entry int64, text, author, at, action string) error {
	_, err := u.tx.ExecContext(ctx, `INSERT INTO entry_revisions(entry_id, text, author, at, action) VALUES (?,?,?,?,?)`, entry, text, author, at, action)
	return err
}

func (u socialUnit) SetText(ctx context.Context, entry int64, text, at string) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE entries SET text = ?, edited_at = ? WHERE id = ?`, text, at, entry)
	return err
}

func (u socialUnit) MarkDeleted(ctx context.Context, entry int64, by, at string) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE entries SET text = '', deleted_at = ?, deleted_by = ? WHERE id = ?`, at, by, entry)
	return err
}

func (u socialUnit) DropNotifications(ctx context.Context, entry int64) error {
	_, err := u.tx.ExecContext(ctx, `DELETE FROM notifications WHERE entry_id = ?`, entry)
	return err
}

func (u socialUnit) PurgeRevisions(ctx context.Context, entry int64, at string) (int64, error) {
	res, err := u.tx.ExecContext(ctx, `UPDATE entry_revisions SET text = '', purged_at = ?, purged_by = ? WHERE entry_id = ? AND purged_at IS NULL`, at, Owner, entry)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (u socialUnit) WorkTask(ctx context.Context, id int64) (issue.WorkTask, error) {
	t, err := getTx(ctx, u.tx, id)
	if err != nil {
		return issue.WorkTask{}, err
	}
	return issue.WorkTask{Project: t.Project, Handle: t.Handle(), Archived: t.ProjectArchived, Remaining: t.RemainingMin, Explicit: t.ExplicitMin}, nil
}

func (u socialUnit) InsertWorklog(ctx context.Context, task int64, author string, minutes int, day, comment string, delta *int) (int64, error) {
	return InsertID(ctx, u.tx, `INSERT INTO worklogs(task_id, author, minutes, day, comment, created_at, delta_min) VALUES (?,?,?,?,?,?,?)`,
		task, author, minutes, day, comment, u.s.Stamp(), delta)
}

func (u socialUnit) SetRemaining(ctx context.Context, task int64, minutes *int) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE tasks SET remaining_min = ?, updated_at = ? WHERE id = ?`, minutes, u.s.Stamp(), task)
	return err
}

func (u socialUnit) Worklog(ctx context.Context, id int64) (issue.WorkRow, bool, error) {
	ws, err := u.s.scanWorklogs(ctx, u.tx, `id = ?`, id)
	if err != nil || len(ws) == 0 {
		return issue.WorkRow{}, false, err
	}
	w := ws[0]
	return issue.WorkRow{ID: w.ID, Task: w.TaskID, Author: w.Author, Minutes: w.Minutes, Day: w.Day, Delta: w.Delta}, true, nil
}

func (u socialUnit) DeleteWorklog(ctx context.Context, id int64) error {
	_, err := u.tx.ExecContext(ctx, `DELETE FROM worklogs WHERE id = ?`, id)
	return err
}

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
