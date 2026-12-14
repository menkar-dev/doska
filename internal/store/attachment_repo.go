package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// Вложения: весь SQL таблицы attachments; правила (размер, тип, квота, число на задачу, права удаления) — в
// internal/issue, содержимое файлов — в attachments.go. Чтения задач для правил — в taskTx.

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

// Учёт файлов содержимого: что на них ссылается и что ждёт ротации снимков (attachments.go держит сами файлы).

// orphanHashes — хэши файлов без строк, которые ещё держат снимки базы; нечитаемая строка пропускается.
func orphanHashes(ctx context.Context, q Querier) []string {
	rows, err := q.QueryContext(ctx, `SELECT sha256 FROM attachment_orphans`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		if rows.Scan(&h) != nil {
			continue
		}
		out = append(out, h)
	}
	return out
}

// usedHashes — хэши содержимого, на которое есть строки вложений.
func usedHashes(ctx context.Context, q Querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT sha256 FROM attachments`)
	if err != nil {
		return nil, err
	}
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// orphanSinceMap — когда содержимое осталось без строк.
func orphanSinceMap(ctx context.Context, q Querier) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	rows, err := q.QueryContext(ctx, `SELECT sha256, since FROM attachment_orphans`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var h, since string
		if err := rows.Scan(&h, &since); err != nil {
			rows.Close()
			return nil, err
		}
		at, _ := time.Parse(TimeLayout, since)
		out[h] = at
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// forgetOrphan — файл удалён с диска: запись об ожидании ротации не нужна.
func forgetOrphan(ctx context.Context, db *sql.DB, sum string) {
	db.ExecContext(ctx, `DELETE FROM attachment_orphans WHERE sha256 = ?`, sum)
}

// contentRefs — сколько строк вложений ссылается на содержимое; ok — запрос прошёл.
func contentRefs(ctx context.Context, q Querier, sum string) (n int, ok bool) {
	return n, q.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachments WHERE sha256 = ?`, sum).Scan(&n) == nil
}

// snapshotHashes — хэши содержимого в снимке базы (только чтение).
func snapshotHashes(ctx context.Context, snap string) ([]string, error) {
	db, err := sql.Open("sqlite", "file:"+snap+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return usedHashes(ctx, db)
}
