// Package service — сценарии записи доски. Адаптеры (web, mcp) разбирают вход и кодируют ответ,
// запись идёт через Service; пока он только передаёт вызов в store.
package service

import (
	"context"
	"io"

	"github.com/menkar-dev/doska/internal/store"
)

// Service — единственная точка записи для REST, UI и MCP.
type Service struct{ st *store.Store }

// New собирает сервис над хранилищем.
func New(st *store.Store) *Service { return &Service{st: st} }

// Resolve — номер или ключ задачи в её номер.
func (s *Service) Resolve(ctx context.Context, ref string) (int64, error) {
	return s.st.Resolve(ctx, ref)
}

// Ref — ссылка на задачу из JSON (число, номер или ключ); nil и пустая строка — 0.
func (s *Service) Ref(ctx context.Context, v any) (int64, error) { return s.st.ResolveAny(ctx, v) }

// RefRequired — как Ref, но пустая ссылка отказ empty: текст отказа у каждого канала свой.
func (s *Service) RefRequired(ctx context.Context, v any, empty func() error) (int64, error) {
	id, err := s.st.ResolveAny(ctx, v)
	if err == nil && id == 0 {
		err = empty()
	}
	return id, err
}

// Created — итог создания: id нужен и тогда, когда перечитать задачу после записи не вышло.
type Created struct {
	ID      int64
	Task    *store.Task
	ReadErr error
}

// Full — задача и ошибка перечитывания: ответ без «короткого» вида.
func (c *Created) Full() (*store.Task, error) { return c.Task, c.ReadErr }

// Updated — итог правки; Before заполнен, только если его просили.
type Updated struct {
	Before, After *store.Task
	ReadErr       error
}

// Full — задача после правки и ошибка перечитывания.
func (u *Updated) Full() (*store.Task, error) { return u.After, u.ReadErr }

// Create заводит задачу.
func (s *Service) Create(ctx context.Context, n store.NewTask) (*Created, error) {
	id, t, readErr, err := s.st.CreateRaw(ctx, n)
	if err != nil {
		return nil, err
	}
	return &Created{ID: id, Task: t, ReadErr: readErr}, nil
}

// Update правит задачу; withBefore читает её «до» в той же транзакции, и тогда ошибка
// перечитывания после записи не ошибка запроса (After == nil).
func (s *Service) Update(ctx context.Context, id int64, p store.Patch, withBefore bool) (*Updated, error) {
	before, after, readErr, err := s.st.UpdateSnap(ctx, id, p, withBefore)
	if err != nil {
		return nil, err
	}
	if withBefore {
		readErr = nil
	}
	return &Updated{Before: before, After: after, ReadErr: readErr}, nil
}

// BulkEdit — пакетная правка.
func (s *Service) BulkEdit(ctx context.Context, in store.BulkInput) (*store.BulkResult, error) {
	return s.st.BulkEdit(ctx, in)
}

// Comment добавляет комментарий.
func (s *Service) Comment(ctx context.Context, id int64, author, text string) (*store.Entry, error) {
	return s.st.Comment(ctx, id, author, text)
}

// Link ставит связь; added=false — она уже стояла.
func (s *Service) Link(ctx context.Context, from int64, typ string, to int64, author string) (added bool, err error) {
	return s.st.LinkAdded(ctx, from, typ, to, author)
}

// Unlink снимает связь.
func (s *Service) Unlink(ctx context.Context, from int64, typ string, to int64, author string) error {
	return s.st.Unlink(ctx, from, typ, to, author)
}

// Move переставляет задачу в бэклоге.
func (s *Service) Move(ctx context.Context, id, before, after int64, author string) (*store.Task, error) {
	return s.st.Move(ctx, id, before, after, author)
}

// EditComment правит комментарий.
func (s *Service) EditComment(ctx context.Context, id int64, author, text string, anyAuthor bool) (*store.Entry, error) {
	return s.st.EditComment(ctx, id, author, text, anyAuthor)
}

// DeleteComment удаляет комментарий.
func (s *Service) DeleteComment(ctx context.Context, id int64, author string, anyAuthor bool) error {
	return s.st.DeleteComment(ctx, id, author, anyAuthor)
}

// PurgeCommentHistory стирает прежние тексты комментария.
func (s *Service) PurgeCommentHistory(ctx context.Context, id int64) (int, error) {
	return s.st.PurgeCommentHistory(ctx, id)
}

// Attach кладёт вложение.
func (s *Service) Attach(ctx context.Context, taskID int64, name, author string, r io.Reader) (*store.Attachment, error) {
	return s.st.Attach(ctx, taskID, name, author, r)
}

// DeleteAttachment удаляет вложение.
func (s *Service) DeleteAttachment(ctx context.Context, id int64, author string, anyAuthor bool) error {
	return s.st.DeleteAttachment(ctx, id, author, anyAuthor)
}

// MarkRead отмечает уведомления прочитанными.
func (s *Service) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	return s.st.MarkRead(ctx, who, ids, all)
}

// Watch подписывает на задачу или отписывает.
func (s *Service) Watch(ctx context.Context, taskID int64, who string, on bool) ([]store.Watcher, error) {
	return s.st.Watch(ctx, taskID, who, on)
}

// LogWork списывает время на задачу.
func (s *Service) LogWork(ctx context.Context, id int64, in store.LogWorkInput) (*store.Worklog, error) {
	return s.st.LogWork(ctx, id, in)
}

// DeleteWorklog удаляет запись времени.
func (s *Service) DeleteWorklog(ctx context.Context, wid int64, author string, anyAuthor bool) error {
	return s.st.DeleteWorklog(ctx, wid, author, anyAuthor)
}

// CreateFilter сохраняет фильтр.
func (s *Service) CreateFilter(ctx context.Context, in store.FilterInput) (*store.SavedFilter, error) {
	return s.st.CreateFilter(ctx, in)
}

// UpdateFilter правит фильтр.
func (s *Service) UpdateFilter(ctx context.Context, id int64, in store.FilterInput, anyAuthor bool) (*store.SavedFilter, error) {
	return s.st.UpdateFilter(ctx, id, in, anyAuthor)
}

// DeleteFilter удаляет фильтр.
func (s *Service) DeleteFilter(ctx context.Context, id int64, author string, anyAuthor bool) error {
	return s.st.DeleteFilter(ctx, id, author, anyAuthor)
}
