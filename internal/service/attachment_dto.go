package service

import (
	"io"

	"github.com/menkar-dev/doska/internal/issue"
)

// JSON-форма DTO — контракт API, её стерегут эталоны.

// AttachmentDTO — вложение наружу.
type AttachmentDTO struct {
	ID        int64  `json:"id"`
	TaskID    int64  `json:"task_id"`
	Name      string `json:"name"`
	Mime      string `json:"mime"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
	// Image — безопасная растровая картинка: у неё превью, остальное только скачивается.
	Image bool   `json:"image"`
	URL   string `json:"url"`
}

// AttachInputDTO — вход загрузки: имя файла, автор и тело как есть.
type AttachInputDTO struct {
	Name   string
	Author string
	Body   io.Reader
}

func attachmentDTO(a *issue.Attachment) *AttachmentDTO {
	return &AttachmentDTO{ID: a.ID, TaskID: a.Task, Name: a.Name, Mime: a.Mime, Size: a.Size, SHA256: a.SHA256,
		Author: a.Author, CreatedAt: a.CreatedAt, Image: a.Image(), URL: a.URL()}
}

func attachmentDTOs(as []*issue.Attachment) []*AttachmentDTO {
	out := make([]*AttachmentDTO, 0, len(as))
	for _, a := range as {
		out = append(out, attachmentDTO(a))
	}
	return out
}

// model — то, что нужно каталогу файлов, чтобы найти содержимое.
func (a *AttachmentDTO) model() *issue.Attachment {
	return &issue.Attachment{ID: a.ID, Task: a.TaskID, Name: a.Name, Mime: a.Mime, Size: a.Size, SHA256: a.SHA256}
}
