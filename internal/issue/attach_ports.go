package issue

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// Attachment — вложение: строка метаданных; содержимое лежит в каталоге файлов под именем SHA256.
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

// MarshalJSON не даёт закодировать модель мимо DTO: забытое место падает, а не меняет ответ молча.
func (Attachment) MarshalJSON() ([]byte, error) {
	return nil, errors.New("issue.Attachment:not-encodable:use-service.AttachmentDTO")
}

// inlineImages — что отдаётся inline и годится в превью. SVG нет намеренно: в нём бывает скрипт.
var inlineImages = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// Image — безопасная растровая картинка: на странице у неё превью, остальное (и SVG, и HTML) только скачивается.
func (a Attachment) Image() bool { return inlineImages[a.Mime] }

// URL — где лежит содержимое (для страницы задачи и ответов API).
func (a Attachment) URL() string { return fmt.Sprintf("/api/v1/attachments/%d/raw", a.ID) }

// AttachRepo — чтения строк вложений; правил нет.
type AttachRepo interface {
	// Attachment — вложение по номеру; found == false — такого нет.
	Attachment(ctx context.Context, id int64) (a *Attachment, found bool, err error)
	// TaskAttachments — вложения задачи по возрастанию номера.
	TaskAttachments(ctx context.Context, task int64) ([]*Attachment, error)
}

// AttachTx — репозиторий над единицей работы: чтения видят её записи; пишет только таблицу вложений.
type AttachTx interface {
	AttachRepo
	// HasContent — есть ли строка с таким содержимым.
	HasContent(ctx context.Context, sum string) (bool, error)
	// UsedBytes — сколько занимают вложения: разные файлы по строкам.
	UsedBytes(ctx context.Context) (int64, error)
	CountAttachments(ctx context.Context, task int64) (int, error)
	InsertAttachment(ctx context.Context, task int64, name, mime string, size int64, sum, author string) (int64, error)
	DeleteAttachment(ctx context.Context, id int64) error
}

// AttachScope — то, на чём решают сценарии вложений внутри единицы работы: события журнала, чтения и правка
// задачи, на которых держатся правила, и репозиторий вложений.
type AttachScope interface {
	// Sink — запись журнала о добавленном и удалённом вложении.
	Sink
	AttachTx
	// ProjectOfTask — проект задачи; found == false — задачи нет.
	ProjectOfTask(ctx context.Context, task int64) (project string, found bool, err error)
	ProjectWritable(ctx context.Context, project string) error
	// KeptNote — пояснение к отказу по квоте: сколько ещё лежит файлов без строк.
	KeptNote(ctx context.Context) string
	Touch(ctx context.Context, task int64) error
}

// AttachUnits — граница транзакции сценариев вложений.
type AttachUnits interface {
	Write(ctx context.Context, fn func(AttachScope) error) error
	// CheckProjectWritable — задача есть и её проект не в архиве.
	CheckProjectWritable(ctx context.Context, task int64) error
}

// Upload — загруженное содержимое, ещё не под своим именем: хэш, размер и начало для определения типа.
type Upload struct {
	Sum  string
	Size int64
	Head []byte
	// Handle — как хранилище находит свой временный файл.
	Handle any
}

// AttachFiles — каталог файлов содержимого: он не SQL-репозиторий, а ввод-вывод.
type AttachFiles interface {
	// Limits — пределы каталога файлов; ok == false — каталога нет.
	Limits() (l AttachLimits, ok bool)
	// Stage читает содержимое во временный файл не больше Max+1 байт.
	Stage(r io.Reader) (*Upload, error)
	// Discard убирает временный файл отклонённой загрузки.
	Discard(u *Upload)
	// Publish ставит содержимое под его имя; release снимает блокировку публикации — её держат до
	// конца единицы работы, чтобы откат чужой загрузки того же содержимого не удалил файл между делом.
	Publish(u *Upload) (created bool, release func(), err error)
	// DropUnused удаляет файл, на который нет строки (вызывать между Publish и release).
	DropUnused(ctx context.Context, sum string)
	// Reclaim убирает файлы без строк, срок хранения которых вышел.
	Reclaim(ctx context.Context)
	// Open — содержимое вложения.
	Open(a *Attachment) (io.ReadCloser, error)
}
