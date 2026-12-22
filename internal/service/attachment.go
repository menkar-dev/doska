package service

import (
	"context"
	"io"

	"github.com/menkar-dev/doska/internal/issue"
)

// AttachmentService — вложения задач: права записи в задачу, видимость, граница транзакции, DTO наружу. Правила
// (размер, тип, квота, число на задачу, кто удаляет) — в issue; строки пишет attachmentTx, файлы — каталог.
type AttachmentService struct {
	repo  issue.AttachRepo  // чтения вне транзакции
	units issue.AttachUnits // граница транзакции записей
	files issue.AttachFiles // каталог содержимого
	tasks issue.TaskRepo    // проект задачи: от него права
	acl   Access
}

func NewAttachmentService(repo issue.AttachRepo, units issue.AttachUnits, files issue.AttachFiles, tasks issue.TaskRepo, acl Access) *AttachmentService {
	return &AttachmentService{repo: repo, units: units, files: files, tasks: tasks, acl: acl}
}

func (s *Service) Attachments() *AttachmentService { return s.attachments }

// Limits — предел одного файла; ok == false — каталога вложений нет.
func (s *AttachmentService) Limits() (max int64, ok bool) {
	l, ok := s.files.Limits()
	return l.Max, ok
}

// List — вложения задачи; невидимая задача отвечает как несуществующая.
func (s *AttachmentService) List(ctx context.Context, task int64) ([]*AttachmentDTO, error) {
	as, err := issue.TaskAttachmentList(ctx, s.repo, s.tasks, s.acl, task)
	if err != nil {
		return nil, err
	}
	return attachmentDTOs(as), nil
}

// Get — вложение; вложение невидимой задачи отвечает как несуществующее.
func (s *AttachmentService) Get(ctx context.Context, id int64) (*AttachmentDTO, error) {
	a, err := issue.LoadAttachment(ctx, s.repo, s.tasks, s.acl, id)
	if err != nil {
		return nil, err
	}
	return attachmentDTO(a), nil
}

// Open — содержимое вложения; закрывает вызывающий.
func (s *AttachmentService) Open(a *AttachmentDTO) (io.ReadCloser, error) {
	return s.files.Open(a.model())
}

// Attach прикладывает файл к задаче; задача архивного проекта — только чтение.
func (s *AttachmentService) Attach(ctx context.Context, task int64, in AttachInputDTO) (*AttachmentDTO, error) {
	if err := issue.CheckTask(ctx, s.tasks, s.acl, task, issue.PermEdit); err != nil {
		return nil, err
	}
	id, err := issue.Attach(ctx, s.units, s.files, task, in.Name, in.Author, in.Body)
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// Delete удаляет вложение: чужое по токену нельзя, администратор в интерфейсе удаляет любое.
func (s *AttachmentService) Delete(ctx context.Context, id int64, author string) error {
	anyAuthor, err := issue.CheckAttachmentDelete(ctx, s.repo, s.tasks, s.acl, id, author, s.acl.ViaUI(ctx))
	if err != nil {
		return err
	}
	return issue.DeleteAttachment(ctx, s.units, s.files, id, author, anyAuthor)
}
