package issue

import (
	"context"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Уведомления и подписки: кто кого может отметить и на что подписаться. Строки пишет хранилище.

// NotifyMax — сколько уведомлений отдаёт список за раз; отметить за раз можно впятеро больше.
const NotifyMax = 200

// Watcher — кто следит за задачей.
type Watcher struct {
	Who   string `json:"who"`
	Since string `json:"since"`
}

// NotifyRepo — порт сценариев уведомлений.
type NotifyRepo interface {
	// Addressee — чьи уведомления: вошедший пользователь видит только свои, остальные называют адресата сами.
	Addressee(ctx context.Context, who string) string
	// CheckWrite — в задачу можно писать: невидимая 404, у читателя 403.
	CheckWrite(ctx context.Context, task int64) error
	// MarkRead отмечает прочитанными уведомления адресата: перечисленные или все; чужие номера не трогает.
	MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error)
	// SetWatch подписывает или отписывает who и отдаёт наблюдателей; нет задачи — отказ «нет такой».
	SetWatch(ctx context.Context, task int64, who string, on bool) ([]Watcher, error)
}

// MarkRead — отметить прочитанными свои уведомления: перечисленные или все (ids пусто и all).
func MarkRead(ctx context.Context, r NotifyRepo, who string, ids []int64, all bool) (int, error) {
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
	return r.MarkRead(ctx, who, ids, all)
}

// Watch — подписаться на задачу или отписаться. Подписывают только себя: who — автор запроса.
func Watch(ctx context.Context, r NotifyRepo, task int64, who string, on bool) ([]Watcher, error) {
	if err := r.CheckWrite(ctx, task); err != nil {
		return nil, err
	}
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
	return r.SetWatch(ctx, task, who, on)
}
