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

// Encoding that skips the DTO fails instead of silently changing the answer.
func (Attachment) MarshalJSON() ([]byte, error) {
	return nil, errors.New("issue.Attachment:not-encodable:use-service.AttachmentDTO")
}

// No SVG: it can carry script.
var inlineImages = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func (a Attachment) Image() bool { return inlineImages[a.Mime] }

func (a Attachment) URL() string { return fmt.Sprintf("/api/v1/attachments/%d/raw", a.ID) }

type AttachRepo interface {
	Attachment(ctx context.Context, id int64) (a *Attachment, found bool, err error)
	TaskAttachments(ctx context.Context, task int64) ([]*Attachment, error)
}

// Writes the attachment table only.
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

// Not under its final name yet.
type Upload struct {
	Sum    string
	Size   int64
	Head   []byte
	Handle any
}

// File input and output, not an SQL repository.
type AttachFiles interface {
	Limits() (l AttachLimits, ok bool)
	// Reads at most Max+1 bytes.
	Stage(r io.Reader) (*Upload, error)
	Discard(u *Upload)
	// release is held until the unit of work ends, so a rollback of another upload of the same content
	// cannot remove the file.
	Publish(u *Upload) (created bool, release func(), err error)
	// Call between Publish and release.
	DropUnused(ctx context.Context, sum string)
	// Removes only files whose retention has passed.
	Reclaim(ctx context.Context)
	Open(a *Attachment) (io.ReadCloser, error)
}
