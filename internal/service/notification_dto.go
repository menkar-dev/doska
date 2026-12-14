package service

import "github.com/menkar-dev/doska/internal/issue"

// JSON-форма DTO — контракт API, её стерегут эталоны.

// NotificationDTO — уведомление наружу.
type NotificationDTO struct {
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

// WatcherDTO — кто следит за задачей.
type WatcherDTO struct {
	Who   string `json:"who"`
	Since string `json:"since"`
}

// NotifyFilterDTO — запрос входящего. Page — постраничный режим REST: Limit без потолка, курсор по номеру.
type NotifyFilterDTO struct {
	Who        string
	UnreadOnly bool
	Limit      int
	Page       bool
	After      int64
	Asc        bool
	WithTotal  bool
}

// NotificationPageDTO — страница уведомлений; Total == -1, если честного числа нет.
type NotificationPageDTO struct {
	Items  []*NotificationDTO
	Unread int
	More   bool
	LastID int64
	Total  int
}

func (f NotifyFilterDTO) model() issue.NotifyFilter {
	return issue.NotifyFilter{Who: f.Who, UnreadOnly: f.UnreadOnly, Limit: f.Limit, Page: f.Page, After: f.After, Asc: f.Asc, WithTotal: f.WithTotal}
}

func notificationDTO(n *issue.Notification) *NotificationDTO {
	return &NotificationDTO{ID: n.ID, Kind: n.Kind, TaskID: n.TaskID, TaskKey: n.TaskKey, TaskTitle: n.TaskTitle,
		EntryID: n.EntryID, EntryKind: n.EntryKind, Author: n.Author, Text: n.Text, At: n.At, Read: n.Read}
}

func notificationPageDTO(p *issue.NotificationPage) *NotificationPageDTO {
	items := make([]*NotificationDTO, 0, len(p.Items))
	for _, n := range p.Items {
		items = append(items, notificationDTO(n))
	}
	return &NotificationPageDTO{Items: items, Unread: p.Unread, More: p.More, LastID: p.LastID, Total: p.Total}
}

func watcherDTOs(ws []issue.Watcher) []*WatcherDTO {
	out := make([]*WatcherDTO, 0, len(ws))
	for _, w := range ws {
		out = append(out, &WatcherDTO{Who: w.Who, Since: w.Since})
	}
	return out
}
