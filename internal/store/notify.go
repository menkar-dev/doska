package store

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Наблюдатели и уведомления. Следят автор, исполнитель, комментаторы и подписавшиеся; каждая
// запись журнала — уведомление наблюдателям, кроме автора. Это делают триггеры в базе (миграция
// №16), так что путь записи значения не имеет: забыть уведомить нельзя. @упоминание — уведомление
// mention; в описании считаются только новые упоминания.

// mentionRe — @имя: буквы, цифры, «.», «_», «-»; перед @ не буква и не цифра
// (почта user@host — не упоминание).
var mentionRe = regexp.MustCompile(`(?:^|[^\pL\pN_.@/-])@([\pL\pN][\pL\pN._-]{0,63})`)

const mentionMax = 20

// mentions — упомянутые в тексте имена (нормализованные, без повторов).
// Блоки кода и `код` не считаются.
func mentions(text string) []string {
	text = stripCode(text)
	seen := map[string]bool{}
	var out []string
	for _, m := range mentionRe.FindAllStringSubmatch(text, -1) {
		who := NormAssignee(strings.TrimRight(m[1], "._-"))
		if who == "" || seen[who] {
			continue
		}
		seen[who] = true
		out = append(out, who)
		if len(out) == mentionMax {
			break
		}
	}
	return out
}

// stripCode убирает ```блоки``` и `код`: @ внутри них — не упоминание.
func stripCode(s string) string {
	var b strings.Builder
	inFence := false
	for _, line := range strings.SplitAfter(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			b.WriteString("\n")
			continue
		}
		if inFence {
			b.WriteString("\n")
			continue
		}
		parts := strings.Split(line, "`")
		for i, p := range parts {
			if i%2 == 0 {
				b.WriteString(p)
			} else {
				b.WriteString(" ")
			}
		}
	}
	return b.String()
}

// mentionTx — уведомить упомянутых в text (кроме автора и тех, кто был
// упомянут уже в prev) записью журнала entryID. Будят только известных:
// владельца и тех, кто уже есть на доске, — наблюдатель, автор записи,
// исполнитель. @что-угодно иначе плодило бы уведомления никому.
func (s *Store) mentionTx(tx *sql.Tx, taskID, entryID int64, author, text, prev string) error {
	was := map[string]bool{}
	for _, w := range mentions(prev) {
		was[w] = true
	}
	for _, who := range mentions(text) {
		if who == author || was[who] {
			continue
		}
		known, err := knownIdentity(tx, who)
		if err != nil {
			return err
		}
		if !known {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO notifications(who, task_id, entry_id, kind, at) VALUES (?,?,?, 'mention', ?)
			ON CONFLICT(who, entry_id) DO UPDATE SET kind = 'mention'`, who, taskID, entryID, s.Stamp()); err != nil {
			return err
		}
	}
	return nil
}

// serviceNames — служебные подписи, не адресаты и не наблюдатели.
var serviceNames = map[string]bool{"api": true, "неизвестно": true}

// knownIdentity — владелец или имя, которое уже встречается на доске.
func knownIdentity(q Querier, who string) (bool, error) {
	if who == Owner {
		return true, nil
	}
	if serviceNames[who] {
		return false, nil
	}
	var x bool
	err := q.QueryRow(`SELECT EXISTS (SELECT 1 FROM watchers WHERE who = ?) OR EXISTS (SELECT 1 FROM entries WHERE author = ?)
		OR EXISTS (SELECT 1 FROM tasks WHERE assignee = ?)`, who, who, who).Scan(&x)
	return x, err
}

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

const NotifyMax = 200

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
			if n.EntryKind != "event" || !hv.hides(raw[i]) {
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

// MarkRead — отметить прочитанными свои уведомления: перечисленные или все
// (ids пусто и all). Чужие номера молча не трогаются — адресат в условии.
func (s *Store) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	who = NormAssignee(WhoFor(ctx, who))
	if who == "" {
		return 0, i18n.Invalid("err.notify.need_author")
	}
	if !all && len(ids) == 0 {
		return 0, i18n.Invalid("err.notify.which")
	}
	if len(ids) > NotifyMax*5 {
		return 0, i18n.Invalid("err.notify.max", NotifyMax*5)
	}
	var n int64
	err := s.Write(ctx, func(tx *sql.Tx) error {
		q := `UPDATE notifications SET read_at = ? WHERE who = ? AND read_at IS NULL`
		args := []any{s.Stamp(), who}
		if !all {
			// #nosec G202 -- плейсхолдеры по числу id
			q += ` AND id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
			for _, id := range ids {
				args = append(args, id)
			}
		}
		res, err := tx.Exec(q, args...)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return nil
	})
	return int(n), err
}

// Watcher — кто следит за задачей.
type Watcher struct {
	Who   string `json:"who"`
	Since string `json:"since"`
}

func (s *Store) Watchers(ctx context.Context, taskID int64) ([]Watcher, error) {
	if err := s.CanSeeTask(ctx, taskID); err != nil {
		return nil, err
	}
	if _, err := s.Get(ctx, taskID); err != nil {
		return nil, err
	}
	return watchersOf(s.DB, taskID)
}

func watchersOf(q Querier, taskID int64) ([]Watcher, error) {
	rows, err := q.Query(`SELECT who, since FROM watchers WHERE task_id = ? ORDER BY who <> ?, since, who`, taskID, Owner)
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

// Watch — подписаться на задачу или отписаться. Подписывают только себя: who — это
// автор запроса.
func (s *Store) Watch(ctx context.Context, taskID int64, who string, on bool) ([]Watcher, error) {
	if err := s.canWriteTask(ctx, taskID); err != nil {
		return nil, err
	}
	who = NormAssignee(who)
	if who == "" {
		return nil, i18n.Invalid("err.notify.watch_need_author")
	}
	if serviceNames[who] {
		return nil, i18n.Invalid("err.notify.service_name", who)
	}
	if utf8.RuneCountInString(who) > 64 {
		return nil, i18n.Invalid("err.notify.name_long")
	}
	var out []Watcher
	err := s.Write(ctx, func(tx *sql.Tx) error {
		var x int
		if err := tx.QueryRow(`SELECT 1 FROM tasks WHERE id = ?`, taskID).Scan(&x); err != nil {
			if err == sql.ErrNoRows {
				return i18n.NotFound("err.nf.issue_id", taskID)
			}
			return err
		}
		var err error
		if on {
			_, err = tx.Exec(`INSERT INTO watchers(task_id, who, since) VALUES (?,?,?) ON CONFLICT DO NOTHING`, taskID, who, s.Stamp())
		} else {
			_, err = tx.Exec(`DELETE FROM watchers WHERE task_id = ? AND who = ?`, taskID, who)
		}
		if err != nil {
			return err
		}
		out, err = watchersOf(tx, taskID)
		return err
	})
	return out, err
}

// unreadAgentDays — сколько живут непрочитанные уведомления агентов: агент,
// который их не забирает, копил бы их вечно. Владельцу — без срока.
const unreadAgentDays = 30

// PruneNotifications — прочитанные старше days дней и непрочитанные агентов
// старше unreadAgentDays уходят (раз в сутки).
func (s *Store) PruneNotifications(days int) (int, error) {
	var n int64
	err := s.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM notifications WHERE (read_at IS NOT NULL AND read_at < ?)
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
