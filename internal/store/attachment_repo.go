package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/issue"
)

// Вложения: весь SQL таблицы attachments; правила (размер, тип, квота, число на задачу, права удаления) — в
// internal/issue, содержимое файлов — в attachments.go. Чтения задач для правил — в taskTx.

// Attachment — модель вложения из internal/issue.
type Attachment = issue.Attachment

// attachmentRepo — чтения вложений: запросы и сборка модели. Записей у него нет по типу: пишет только attachmentTx.
type attachmentRepo struct{ q Querier }

// attachmentTx — репозиторий над транзакцией единицы работы: чтения видят её записи, записи идут в неё.
type attachmentTx struct {
	attachmentRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.AttachRepo = attachmentRepo{}
	_ issue.AttachTx   = attachmentTx{}
)

// AttachRepo — чтения вложений вне единицы работы.
func (s *Store) AttachRepo() issue.AttachRepo { return attachmentRepo{s.DB} }

// AttachUnits — граница транзакции сценариев вложений.
func (s *Store) AttachUnits() issue.AttachUnits { return attachUnits{s} }

type attachUnits struct{ s *Store }

func (r attachUnits) Write(ctx context.Context, fn func(issue.AttachScope) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(newAttachUnit(r.s, tx)) })
}

func (r attachUnits) CheckProjectWritable(ctx context.Context, task int64) error {
	t, err := r.s.Get(ctx, task)
	if err != nil {
		return err
	}
	return newAttachUnit(r.s, nil).ProjectWritable(ctx, t.Project)
}

// attachUnit — единица работы вложений: репозиторий вложений, чтения и правка задачи и события журнала через
// обработчики эффектов.
type attachUnit struct {
	attachmentTx
	issue.Rules
	s  *Store
	tx *sql.Tx
}

var _ issue.AttachScope = attachUnit{}

func newAttachUnit(s *Store, tx *sql.Tx) attachUnit {
	u := newTaskUnit(s, tx)
	return attachUnit{attachmentTx{attachmentRepo{u.q}, tx, s.Stamp}, issue.UnitRules(u), s, tx}
}

func (u attachUnit) Emit(ctx context.Context, e issue.Event) error {
	return u.s.effects(u.tx).Emit(ctx, e)
}

func (u attachUnit) Touch(ctx context.Context, task int64) error {
	return u.s.taskTx(u.q, u.tx).Touch(ctx, task)
}

func (u attachUnit) ProjectOfTask(ctx context.Context, task int64) (string, bool, error) {
	return u.s.taskTx(u.q, u.tx).ProjectOf(ctx, task)
}

func (u attachUnit) KeptNote(ctx context.Context) string { return u.s.Files.keptNote(ctx, u.q) }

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
		if err := rows.Scan(&a.ID, &a.Task, &a.Name, &a.Mime, &a.Size, &a.SHA256, &a.Author, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

func (r attachmentRepo) Attachment(ctx context.Context, id int64) (*Attachment, bool, error) {
	as, err := scanAttachments(ctx, r.q, "id = ?", id)
	if err != nil || len(as) == 0 {
		return nil, false, err
	}
	return as[0], true, nil
}

func (r attachmentRepo) TaskAttachments(ctx context.Context, task int64) ([]*Attachment, error) {
	return scanAttachments(ctx, r.q, "task_id = ?", task)
}

func (r attachmentRepo) HasContent(ctx context.Context, sum string) (bool, error) {
	var known bool
	err := r.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM attachments WHERE sha256 = ?)`, sum).Scan(&known)
	return known, err
}

// UsedBytes — сколько занимают вложения: разные файлы по строкам.
func (r attachmentRepo) UsedBytes(ctx context.Context) (int64, error) {
	var used int64
	err := r.q.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM (SELECT MAX(size) AS size FROM attachments GROUP BY sha256)`).Scan(&used)
	return used, err
}

func (r attachmentRepo) CountAttachments(ctx context.Context, task int64) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachments WHERE task_id = ?`, task).Scan(&n)
	return n, err
}

func (t attachmentTx) InsertAttachment(ctx context.Context, task int64, name, mime string, size int64, sum, author string) (int64, error) {
	return InsertID(ctx, t.tx, `INSERT INTO attachments(task_id, name, mime, size, sha256, author, created_at) VALUES (?,?,?,?,?,?,?)`,
		task, name, mime, size, sum, author, t.stamp())
}

func (t attachmentTx) DeleteAttachment(ctx context.Context, id int64) error {
	_, err := t.tx.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, id)
	return err
}
