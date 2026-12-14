package store

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/issue"
)

// Наблюдатели и уведомления. Следят автор, исполнитель, комментаторы и подписавшиеся; каждая
// запись журнала — уведомление наблюдателям, кроме автора. Это делают триггеры в базе (миграция
// №16), так что путь записи значения не имеет: забыть уведомить нельзя. @упоминание — уведомление
// mention; в описании считаются только новые упоминания.

// Notification — уведомление вместе с тем, о чём оно.
type Notification struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"` // watch — запись в задаче, за которой следите; mention — вас упомянули
	TaskID    int64  `json:"task_id"`
	TaskKey   string `json:"task_key,omitempty"`
	TaskTitle string `json:"task_title"`
	EntryID   int64  `json:"entry_id"`
	EntryKind string `json:"entry_kind"` // comment | event
	Author    string `json:"author"`
	Text      string `json:"text"` // начало записи
	At        string `json:"at"`
	Read      bool   `json:"read"`
}

type NotifyFilter struct {
	Who        string
	UnreadOnly bool
	Limit      int
	// Постраничный режим REST (см. ActivityFilter): Limit без потолка, keyset по id.
	Page   bool
	After  int64
	Asc    bool
	More   *bool
	LastID *int64
	Total  *int
}

const NotifyMax = issue.NotifyMax

// Notifications — уведомления адресата, свежие сверху, и сколько непрочитанных.
func (s *Store) Notifications(ctx context.Context, f NotifyFilter) ([]*Notification, int, error) {
	who := NormAssignee(WhoFor(ctx, f.Who))
	if who == "" {
		who = Owner
	}
	lim := f.Limit
	if !f.Page && (lim <= 0 || lim > NotifyMax) {
		lim = 50
	}
	unread, err := s.Unread(ctx, who)
	if err != nil {
		return nil, 0, err
	}
	from := ` FROM notifications n JOIN tasks t ON t.id = n.task_id JOIN task_state st ON st.task_id = t.id JOIN entries e ON e.id = n.entry_id
		WHERE n.who = ?`
	qargs := []any{who}
	if vis, va := VisSQL(ctx, "t.project"); vis != "" {
		from += ` AND ` + vis
		qargs = append(qargs, va...)
	}
	if f.UnreadOnly {
		from += ` AND n.read_at IS NULL`
	}
	if f.Total != nil {
		*f.Total = -1 // у не-админа часть событий скрывается после выборки: честного числа нет
		if PrincipalOf(ctx) == nil || IsAdmin(ctx) {
			if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+from, qargs...).Scan(f.Total); err != nil {
				return nil, 0, err
			}
		}
	}
	q := `SELECT n.id, n.kind, n.task_id, t.seq, st.project_prefix, t.title, n.entry_id, e.kind, e.author, e.text, e.key, e.args, n.at, n.read_at IS NOT NULL` + from
	order := "DESC"
	if f.Asc {
		order = "ASC"
	}
	if f.After > 0 {
		op := "<"
		if f.Asc {
			op = ">"
		}
		q += ` AND n.id ` + op + ` ?`
		qargs = append(qargs, f.After)
	}
	q += ` ORDER BY n.id ` + order + ` LIMIT ?`
	if f.Page {
		lim++
	}
	var hv *hiddenView
	if PrincipalOf(ctx) != nil && !IsAdmin(ctx) {
		if hv, err = s.newHiddenView(ctx); err != nil {
			return nil, 0, err
		}
	}
	rd := s.renderer(ctx) // до запроса: на одном соединении чтение процессов под открытыми строками зависло бы
	rows, err := s.DB.QueryContext(ctx, q, append(qargs, lim)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*Notification{}
	var raw []string
	for rows.Next() {
		var n Notification
		var seq sql.NullInt64
		var prefix, text string
		var key, args sql.NullString
		if err := rows.Scan(&n.ID, &n.Kind, &n.TaskID, &seq, &prefix, &n.TaskTitle, &n.EntryID, &n.EntryKind, &n.Author, &text, &key, &args, &n.At, &n.Read); err != nil {
			return nil, 0, err
		}
		if n.EntryKind == "event" {
			text = rd.text(key.String, args.String, text)
		}
		if seq.Valid {
			n.TaskKey = taskKey(prefix, &seq.Int64)
		}
		n.Text = excerpt(text, 240)
		out = append(out, &n)
		raw = append(raw, text)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close() // одно соединение: проверки видимости идут после чтения
	if f.Page {
		lim--
		more := len(out) > lim
		if more {
			out, raw = out[:lim], raw[:lim]
		}
		if f.More != nil {
			*f.More = more
		}
		if f.LastID != nil && len(out) > 0 {
			*f.LastID = out[len(out)-1].ID
		}
	}
	if hv != nil {
		keep := out[:0:0]
		for i, n := range out {
			if n.EntryKind != "event" || !hv.hides(ctx, raw[i]) {
				keep = append(keep, n)
			}
		}
		out = keep
	}
	return out, unread, nil
}

func excerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// Unread — сколько непрочитанных у адресата (значок в шапке).
func (s *Store) Unread(ctx context.Context, who string) (int, error) {
	var n int
	q, args := `SELECT COUNT(*) FROM notifications n JOIN tasks t ON t.id = n.task_id WHERE n.who = ? AND n.read_at IS NULL`, []any{NormAssignee(WhoFor(ctx, who))}
	if vis, va := VisSQL(ctx, "t.project"); vis != "" {
		q += ` AND ` + vis
		args = append(args, va...)
	}
	err := s.DB.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// Watcher — кто следит за задачей.
type Watcher = issue.Watcher

func (s *Store) Watchers(ctx context.Context, taskID int64) ([]Watcher, error) {
	if err := s.CanSeeTask(ctx, taskID); err != nil {
		return nil, err
	}
	if _, err := s.Get(ctx, taskID); err != nil {
		return nil, err
	}
	return watchersOf(ctx, s.DB, taskID)
}

func watchersOf(ctx context.Context, q Querier, taskID int64) ([]Watcher, error) {
	rows, err := q.QueryContext(ctx, `SELECT who, since FROM watchers WHERE task_id = ? ORDER BY who <> ?, since, who`, taskID, Owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Watcher{}
	for rows.Next() {
		var w Watcher
		if err := rows.Scan(&w.Who, &w.Since); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// unreadAgentDays — сколько живут непрочитанные уведомления агентов: агент,
// который их не забирает, копил бы их вечно. Владельцу — без срока.
const unreadAgentDays = 30

// PruneNotifications — прочитанные старше days дней и непрочитанные агентов
// старше unreadAgentDays уходят (раз в сутки).
func (s *Store) PruneNotifications(ctx context.Context, days int) (int, error) {
	var n int64
	err := s.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM notifications WHERE (read_at IS NOT NULL AND read_at < ?)
			OR (read_at IS NULL AND who <> ? AND at < ?)`,
			s.Now().UTC().AddDate(0, 0, -days).Format(TimeLayout), Owner,
			s.Now().UTC().AddDate(0, 0, -unreadAgentDays).Format(TimeLayout))
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return nil
	})
	return int(n), err
}
