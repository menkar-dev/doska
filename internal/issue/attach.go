package issue

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Вложения: размер и тип, квота, число на задачу, права удаления. Содержимое хранит каталог файлов
// под именем — SHA-256, в базе — строка с метаданными; ввод-вывод — в хранилище.

// AttachPerTask — сколько вложений может быть у задачи.
const AttachPerTask = 100

// HumanSize — размер для сообщений.
func HumanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// CheckFileName — имя для показа и для Content-Disposition: без путей, управляющих символов и кавычек.
func CheckFileName(v string) (string, error) {
	v = strings.TrimSpace(filepath.Base(strings.ReplaceAll(v, `\`, "/")))
	if v == "" || v == "." || v == "/" {
		return "", i18n.Invalid("err.attach.no_name")
	}
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > 200 {
		return "", i18n.Invalid("err.attach.name_format")
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f || r == '"' {
			return "", i18n.Invalid("err.attach.name_chars")
		}
	}
	return v, nil
}

// DetectMime — тип по началу содержимого; параметры (charset) остаются только у text/*.
func DetectMime(head []byte) string {
	mime := http.DetectContentType(head)
	if i := strings.IndexByte(mime, ';'); i > 0 && !strings.HasPrefix(mime, "text/") {
		mime = mime[:i]
	}
	return mime
}

// Upload — загруженное содержимое, ещё не под своим именем: хэш, размер и начало для определения типа.
type Upload struct {
	Sum  string
	Size int64
	Head []byte
	// Handle — как хранилище находит свой временный файл.
	Handle any
}

// AttachLimits — пределы хранилища файлов: на один файл и на все вместе (0 — без предела).
type AttachLimits struct{ Max, Total int64 }

// AttachRepo — порт сценариев вложений: права, файлы и единица работы.
type AttachRepo interface {
	CheckWrite(ctx context.Context, task int64) error
	CheckWriteAttachment(ctx context.Context, id int64) error
	// Limits — пределы каталога файлов; ok == false — каталога нет.
	Limits() (l AttachLimits, ok bool)
	// CheckProjectWritable — задача видна и её проект не в архиве.
	CheckProjectWritable(ctx context.Context, task int64) error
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
	Write(ctx context.Context, fn func(AttachTx) error) error
}

// AttachRow — вложение глазами правил удаления.
type AttachRow struct {
	ID     int64
	Task   int64
	Name   string
	Author string
}

// AttachTx — чтения и записи сценариев вложений внутри единицы работы; решений в них нет.
type AttachTx interface {
	// Sink — запись журнала о добавленном и удалённом вложении.
	Sink
	// ProjectOfTask — проект задачи; found == false — задачи нет.
	ProjectOfTask(ctx context.Context, task int64) (project string, found bool, err error)
	ProjectWritable(ctx context.Context, project string) error
	// HasContent — есть ли строка с таким содержимым.
	HasContent(ctx context.Context, sum string) (bool, error)
	// UsedBytes — сколько занимают вложения: разные файлы по строкам.
	UsedBytes(ctx context.Context) (int64, error)
	// KeptNote — пояснение к отказу по квоте: сколько ещё лежит файлов без строк.
	KeptNote(ctx context.Context) string
	CountAttachments(ctx context.Context, task int64) (int, error)
	InsertAttachment(ctx context.Context, task int64, name, mime string, size int64, sum, author string) (int64, error)
	Touch(ctx context.Context, task int64) error
	Attachment(ctx context.Context, id int64) (a AttachRow, found bool, err error)
	DeleteAttachment(ctx context.Context, id int64) error
}

// Attach — новое вложение задачи; возвращает номер строки. Задача архивного проекта — только чтение.
func Attach(ctx context.Context, r AttachRepo, task int64, name, author string, body io.Reader) (int64, error) {
	if err := r.CheckWrite(ctx, task); err != nil {
		return 0, err
	}
	lim, ok := r.Limits()
	if !ok {
		return 0, ErrNoFiles
	}
	name, err := CheckFileName(name)
	if err != nil {
		return 0, err
	}
	author = AuthorOr(author)
	if err := r.CheckProjectWritable(ctx, task); err != nil {
		return 0, err
	}
	up, err := r.Stage(body)
	if err != nil {
		return 0, err
	}
	if up.Size > lim.Max {
		r.Discard(up)
		return 0, i18n.Invalid("err.attach.too_large", HumanSize(lim.Max))
	}
	if up.Size == 0 {
		r.Discard(up)
		return 0, i18n.Invalid("err.attach.empty")
	}
	mime := DetectMime(up.Head)
	created, release, err := r.Publish(up)
	if err != nil {
		return 0, err
	}
	defer release()
	var id int64
	err = r.Write(ctx, func(tx AttachTx) error {
		project, found, err := tx.ProjectOfTask(ctx, task)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.issue_id", task)
		}
		if err := tx.ProjectWritable(ctx, project); err != nil {
			return err
		}
		// Новое ли содержимое — по строкам, а не по файлу на диске: файл без строк (его держат старые
		// снимки) квоту не обходит.
		if lim.Total > 0 {
			known, err := tx.HasContent(ctx, up.Sum)
			if err != nil {
				return err
			}
			if !known {
				used, err := tx.UsedBytes(ctx)
				if err != nil {
					return err
				}
				if used+up.Size > lim.Total {
					return i18n.Invalid("err.attach.storage_full", HumanSize(used), HumanSize(lim.Total), tx.KeptNote(ctx))
				}
			}
		}
		n, err := tx.CountAttachments(ctx, task)
		if err != nil {
			return err
		}
		if n >= AttachPerTask {
			return i18n.Invalid("err.attach.limit", n)
		}
		if id, err = tx.InsertAttachment(ctx, task, name, mime, up.Size, up.Sum, author); err != nil {
			return err
		}
		if err := tx.Touch(ctx, task); err != nil {
			return err
		}
		return tx.Emit(ctx, &EntryAppended{Task: task, Author: author, Event: Ev("ev.attach_added", name, HumanSize(up.Size))})
	})
	if err != nil {
		if created {
			r.DropUnused(ctx, up.Sum) // наш новый файл без строки — не ждать уборки
		}
		return 0, err
	}
	return id, nil
}

// CanDeleteAttachment — по токену только своё и никогда не владельца; администратор в интерфейсе удаляет любое.
func CanDeleteAttachment(a AttachRow, author string, anyAuthor bool) error {
	if anyAuthor {
		return nil
	}
	if a.Author == Owner {
		return i18n.Forbidden("err.attach.delete_owner", a.Name)
	}
	if a.Author != author {
		return i18n.Forbidden("err.attach.delete_other", a.Name, a.Author)
	}
	return nil
}

// DeleteAttachment удаляет вложение; файл уходит, когда на него больше никто не ссылается.
func DeleteAttachment(ctx context.Context, r AttachRepo, id int64, author string, anyAuthor bool) error {
	if err := r.CheckWriteAttachment(ctx, id); err != nil {
		return err
	}
	author = AuthorOr(author)
	err := r.Write(ctx, func(tx AttachTx) error {
		a, found, err := tx.Attachment(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.attachment", id)
		}
		project, found, err := tx.ProjectOfTask(ctx, a.Task)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.issue_id", a.Task)
		}
		if err := tx.ProjectWritable(ctx, project); err != nil {
			return err
		}
		if err := CanDeleteAttachment(a, author, anyAuthor); err != nil {
			return err
		}
		if err := tx.DeleteAttachment(ctx, id); err != nil {
			return err
		}
		if err := tx.Touch(ctx, a.Task); err != nil {
			return err
		}
		return tx.Emit(ctx, &EntryAppended{Task: a.Task, Author: author, Event: Ev("ev.attach_removed", a.Name)})
	})
	if err != nil {
		return err
	}
	r.Reclaim(ctx)
	return nil
}

// ErrNoFiles — каталог вложений не настроен.
var ErrNoFiles = i18n.Invalid("err.attach.disabled")
