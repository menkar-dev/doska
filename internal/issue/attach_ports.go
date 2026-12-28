package issue

import (
	"context"
	"errors"
	"fmt"
	"io"
)

type Attachment struct {
	ID        int64
	Task      int64
	Name      string
	Mime      string
	Size      int64
	SHA256    string
	Author    string
	CreatedAt string
}

// Забытое кодирование мимо DTO падает, а не меняет ответ молча.
func (Attachment) MarshalJSON() ([]byte, error) {
	return nil, errors.New("issue.Attachment:not-encodable:use-service.AttachmentDTO")
}

// SVG нет намеренно: в нём бывает скрипт.
var inlineImages = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func (a Attachment) Image() bool { return inlineImages[a.Mime] }

func (a Attachment) URL() string { return fmt.Sprintf("/api/v1/attachments/%d/raw", a.ID) }

type AttachRepo interface {
	Attachment(ctx context.Context, id int64) (a *Attachment, found bool, err error)
	TaskAttachments(ctx context.Context, task int64) ([]*Attachment, error)
}

// Пишет только таблицу вложений.
type AttachTx interface {
	AttachRepo
	HasContent(ctx context.Context, sum string) (bool, error)
	UsedBytes(ctx context.Context) (int64, error)
	CountAttachments(ctx context.Context, task int64) (int, error)
	InsertAttachment(ctx context.Context, task int64, name, mime string, size int64, sum, author string) (int64, error)
	DeleteAttachment(ctx context.Context, id int64) error
}

type AttachScope interface {
	Sink
	AttachTx
	ProjectOfTask(ctx context.Context, task int64) (project string, found bool, err error)
	ProjectWritable(ctx context.Context, project string) error
	KeptNote(ctx context.Context) string
	Touch(ctx context.Context, task int64) error
}

type AttachUnits interface {
	Write(ctx context.Context, fn func(AttachScope) error) error
	CheckProjectWritable(ctx context.Context, task int64) error
}

// Ещё не под своим именем.
type Upload struct {
	Sum    string
	Size   int64
	Head   []byte
	Handle any
}

// Не SQL-репозиторий, а ввод-вывод.
type AttachFiles interface {
	Limits() (l AttachLimits, ok bool)
	// Не больше Max+1 байт.
	Stage(r io.Reader) (*Upload, error)
	Discard(u *Upload)
	// release держат до конца единицы работы, чтобы откат чужой загрузки того же содержимого не удалил файл.
	Publish(u *Upload) (created bool, release func(), err error)
	// Вызывать между Publish и release.
	DropUnused(ctx context.Context, sum string)
	// Только файлы с вышедшим сроком хранения.
	Reclaim(ctx context.Context)
	Open(a *Attachment) (io.ReadCloser, error)
}
