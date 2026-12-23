package issue

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Уведомления и подписки: кто кого может отметить и на что подписаться, как читается входящее. Строки пишет
// репозиторий; кого уведомлять о записи журнала, решают обработчики эффектов (effects.go).

// NotifyMax — сколько уведомлений отдаёт список за раз; отметить за раз можно впятеро больше.
const NotifyMax = 200

// notifyExcerpt — сколько символов записи видно в уведомлении.
const notifyExcerpt = 240

// unreadAgentDays — сколько живут непрочитанные уведомления агентов: агент, который их не забирает, копил бы
// их вечно. Владельцу — без срока.
const unreadAgentDays = 30

// Notification — уведомление вместе с тем, о чём оно. Kind: watch — запись в задаче, за которой следят;
// mention — упомянули. EntryKind: comment | event.
type Notification struct {
	ID        int64
	Kind      string
	TaskID    int64
	TaskKey   string
	TaskTitle string
	EntryID   int64
	EntryKind string
	Author    string
	Text      string // из репозитория — целиком, после сценария — начало записи
	At        string
	Read      bool
}

// Watcher — кто следит за задачей.
type Watcher struct {
	Who   string
	Since string
}

// NotifyQuery — запрос репозитория: адресат уже определён, предел и порядок выбраны.
type NotifyQuery struct {
	Who        string
	UnreadOnly bool
	Limit      int
	After      int64
	Asc        bool
	Total      bool
}

// NotifyFilter — запрос читающего. Page — постраничный режим REST: Limit без потолка, курсор по номеру.
type NotifyFilter struct {
	Who        string
	UnreadOnly bool
	Limit      int
	Page       bool
	After      int64
	Asc        bool
	WithTotal  bool
}

// NotificationPage — страница уведомлений; Total == -1, если честного числа нет.
type NotificationPage struct {
	Items  []*Notification
	Unread int
	More   bool
	LastID int64
	Total  int
}

// NotificationRepo — чтения уведомлений и подписчиков: запросы и сборка модели, без правил.
type NotificationRepo interface {
	// Addressee — чьи уведомления: вошедший пользователь видит только свои, остальные называют адресата сами.
	Addressee(ctx context.Context, who string) string
	// Unread — сколько непрочитанных у адресата в видимых проектах.
	Unread(ctx context.Context, who string) (int, error)
	// Notifications — свежие сверху (или по возрастанию), не больше q.Limit; total — сколько подходит без
	// курсора (-1, если q.Total не просили).
	Notifications(ctx context.Context, q NotifyQuery) (items []*Notification, total int, err error)
	// Watchers — подписчики задачи: first идёт первым, остальные по давности.
	Watchers(ctx context.Context, task int64, first string) ([]Watcher, error)
}

// NotificationTx — репозиторий над единицей работы: чтения видят её записи; пишет только notifications и watchers.
type NotificationTx interface {
	NotificationRepo
	// TaskExists — задача есть (подписчика без неё не заводим).
	TaskExists(ctx context.Context, task int64) (bool, error)
	// MarkRead отмечает прочитанными уведомления адресата: перечисленные или все; чужие номера не трогает.
	MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error)
	AddWatcher(ctx context.Context, task int64, who string) error
	RemoveWatcher(ctx context.Context, task int64, who string) error
	// Prune удаляет прочитанные старше readDays и непрочитанные не-владельца старше unreadDays.
	Prune(ctx context.Context, readDays, unreadDays int, owner string) (int, error)
}

// NotificationUnits — граница транзакции сценариев уведомлений.
type NotificationUnits interface {
	Write(ctx context.Context, fn func(NotificationTx) error) error
}

// ReadNotifications — входящее адресата: свежее сверху и сколько непрочитанных. События, в тексте которых названа
// невидимая читающему задача, не отдаются (как в ленте).
func ReadNotifications(ctx context.Context, r NotificationRepo, rights ActivityRights, red LogRedactor, f NotifyFilter) (*NotificationPage, error) {
	who := addressee(ctx, r, f.Who)
	lim := f.Limit
	if !f.Page && (lim <= 0 || lim > NotifyMax) {
		lim = 50
	}
	unread, err := r.Unread(ctx, who)
	if err != nil {
		return nil, err
	}
	q := NotifyQuery{Who: who, UnreadOnly: f.UnreadOnly, Limit: lim, After: f.After, Asc: f.Asc}
	// у читающего не всё часть событий скрывается после выборки: честного числа нет
	q.Total = f.WithTotal && rights.SeesAll(ctx)
	if f.Page {
		q.Limit++
	}
	out, total, err := r.Notifications(ctx, q)
	if err != nil {
		return nil, err
	}
	page := &NotificationPage{Unread: unread, Total: total}
	if f.Page {
		if page.More = len(out) > lim; page.More {
			out = out[:lim]
		}
		if len(out) > 0 {
			page.LastID = out[len(out)-1].ID
		}
	}
	if !rights.SeesAll(ctx) {
		es := make([]Entry, len(out))
		for i, n := range out {
			es[i] = Entry{ID: n.ID, Kind: n.EntryKind, Text: n.Text}
		}
		seen, err := red.RedactLog(ctx, es)
		if err != nil {
			return nil, err
		}
		kept := map[int64]bool{}
		for _, e := range seen {
			kept[e.ID] = true
		}
		vis := out[:0:0]
		for _, n := range out {
			if kept[n.ID] {
				vis = append(vis, n)
			}
		}
		out = vis
	}
	for _, n := range out {
		n.Text = excerpt(n.Text, notifyExcerpt)
	}
	page.Items = out
	return page, nil
}

func excerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// addressee — чья лента читается; никто не назван — владелец.
func addressee(ctx context.Context, r NotificationRepo, who string) string {
	if who = NormAssignee(r.Addressee(ctx, who)); who == "" {
		return Owner()
	}
	return who
}

// UnreadCount — сколько непрочитанных у адресата (значок в шапке).
func UnreadCount(ctx context.Context, r NotificationRepo, who string) (int, error) {
	return r.Unread(ctx, addressee(ctx, r, who))
}

// TaskWatchers — кто следит за задачей; невидимая и несуществующая отвечают одинаково.
func TaskWatchers(ctx context.Context, r NotificationRepo, tasks TaskRepo, rights ProjectRights, task int64) ([]Watcher, error) {
	if rights.Scoped(ctx) {
		if _, err := seeTask(ctx, tasks, rights, task); err != nil {
			return nil, err
		}
	}
	if _, err := LoadTask(ctx, tasks, task, func(p string) bool { return rights.CanSee(ctx, p) }); err != nil {
		return nil, err
	}
	return r.Watchers(ctx, task, Owner())
}

// MarkRead — отметить прочитанными свои уведомления: перечисленные или все (ids пусто и all).
func MarkRead(ctx context.Context, r NotificationRepo, u NotificationUnits, who string, ids []int64, all bool) (int, error) {
	who = NormAssignee(r.Addressee(ctx, who))
	if who == "" {
		return 0, i18n.Invalid("err.notify.need_author")
	}
	if !all && len(ids) == 0 {
		return 0, i18n.Invalid("err.notify.which")
	}
	if len(ids) > NotifyMax*5 {
		return 0, i18n.Invalid("err.notify.max", NotifyMax*5)
	}
	var n int
	err := u.Write(ctx, func(tx NotificationTx) (err error) {
		n, err = tx.MarkRead(ctx, who, ids, all)
		return err
	})
	return n, err
}

// Watch — подписаться на задачу или отписаться. Подписывают только себя: who — автор запроса. Запись в задачу
// (404 невидимой, 403 читателю) проверяет вызывающий.
func Watch(ctx context.Context, u NotificationUnits, task int64, who string, on bool) ([]Watcher, error) {
	who = NormAssignee(who)
	if who == "" {
		return nil, i18n.Invalid("err.notify.watch_need_author")
	}
	if IsServiceName(who) {
		return nil, i18n.Invalid("err.notify.service_name", who)
	}
	if utf8.RuneCountInString(who) > 64 {
		return nil, i18n.Invalid("err.notify.name_long")
	}
	var out []Watcher
	err := u.Write(ctx, func(tx NotificationTx) error {
		ok, err := tx.TaskExists(ctx, task)
		if err != nil {
			return err
		}
		if !ok {
			return i18n.NotFound("err.nf.issue_id", task)
		}
		if on {
			err = tx.AddWatcher(ctx, task, who)
		} else {
			err = tx.RemoveWatcher(ctx, task, who)
		}
		if err != nil {
			return err
		}
		out, err = tx.Watchers(ctx, task, Owner())
		return err
	})
	return out, err
}

// PruneNotifications — прочитанные старше days дней и непрочитанные агентов старше срока уходят.
func PruneNotifications(ctx context.Context, u NotificationUnits, days int) (int, error) {
	var n int
	err := u.Write(ctx, func(tx NotificationTx) (err error) {
		n, err = tx.Prune(ctx, days, unreadAgentDays, Owner())
		return err
	})
	return n, err
}
