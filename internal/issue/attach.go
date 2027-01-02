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

const AttachPerTask = 100

func HumanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// The name also goes into Content-Disposition.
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

// Only text/* keeps the charset.
func DetectMime(head []byte) string {
	mime := http.DetectContentType(head)
	if i := strings.IndexByte(mime, ';'); i > 0 && !strings.HasPrefix(mime, "text/") {
		mime = mime[:i]
	}
	return mime
}

// 0 means no limit.
type AttachLimits struct{ Max, Total int64 }

// The caller checks the right to write to the issue.
func Attach(ctx context.Context, u AttachUnits, f AttachFiles, task int64, name, author string, body io.Reader) (int64, error) {
	lim, ok := f.Limits()
	if !ok {
		return 0, ErrNoFiles
	}
	name, err := CheckFileName(name)
	if err != nil {
		return 0, err
	}
	author = AuthorOr(author)
	if err := u.CheckProjectWritable(ctx, task); err != nil {
		return 0, err
	}
	up, err := f.Stage(body)
	if err != nil {
		return 0, err
	}
	if up.Size > lim.Max {
		f.Discard(up)
		return 0, i18n.Invalid("err.attach.too_large", HumanSize(lim.Max))
	}
	if up.Size == 0 {
		f.Discard(up)
		return 0, i18n.Invalid("err.attach.empty")
	}
	mime := DetectMime(up.Head)
	created, release, err := f.Publish(up)
	if err != nil {
		return 0, err
	}
	defer release()
	var id int64
	err = u.Write(ctx, func(tx AttachScope) error {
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
		// A file is new if no row has it, so one kept on disk only for database copies cannot dodge the quota.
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
			f.DropUnused(ctx, up.Sum) // our new file got no row, so do not wait for the cleanup
		}
		return 0, err
	}
	return id, nil
}

// A token deletes only its own files, and never one from owner.
func CanDeleteAttachment(a *Attachment, author string, anyAuthor bool) error {
	if anyAuthor {
		return nil
	}
	if a.Author == Owner() {
		return i18n.Forbidden("err.attach.delete_owner", a.Name)
	}
	if a.Author != author {
		return i18n.Forbidden("err.attach.delete_other", a.Name, a.Author)
	}
	return nil
}

// The caller checks the right to write to the issue.
func DeleteAttachment(ctx context.Context, u AttachUnits, f AttachFiles, id int64, author string, anyAuthor bool) error {
	author = AuthorOr(author)
	err := u.Write(ctx, func(tx AttachScope) error {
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
	f.Reclaim(ctx)
	return nil
}

var ErrNoFiles = i18n.Invalid("err.attach.disabled")

func CheckAttachmentDelete(ctx context.Context, r AttachRepo, tasks TaskProjects, rights ProjectRights, id int64, author string, ui bool) (bool, error) {
	if checked(ctx, rights) == nil {
		return ui, nil
	}
	a, found, err := r.Attachment(ctx, id)
	if err != nil {
		return false, err
	}
	if !found {
		return false, i18n.NotFound("err.nf.ref", id)
	}
	return checkItem(ctx, tasks, rights, a.Task, id, a.Author, author, true, ui)
}

// An attachment of a hidden issue answers like a missing one.
func LoadAttachment(ctx context.Context, r AttachRepo, tasks TaskProjects, rights ProjectRights, id int64) (*Attachment, error) {
	a, found, err := r.Attachment(ctx, id)
	if err != nil {
		return nil, err
	}
	if rights.Scoped(ctx) {
		if !found {
			return nil, i18n.NotFound("err.nf.ref", id)
		}
		if err := seeOwner(ctx, tasks, rights, a.Task, id); err != nil {
			return nil, err
		}
	}
	if !found {
		return nil, i18n.NotFound("err.nf.attachment", id)
	}
	return a, nil
}

// A hidden issue and a missing one answer alike.
func TaskAttachmentList(ctx context.Context, r AttachRepo, tasks TaskRepo, rights ProjectRights, task int64) ([]*Attachment, error) {
	if rights.Scoped(ctx) {
		if _, err := seeTask(ctx, tasks, rights, task); err != nil {
			return nil, err
		}
	}
	if _, err := LoadTask(ctx, tasks, task, func(p string) bool { return rights.CanSee(ctx, p) }); err != nil {
		return nil, err
	}
	return r.TaskAttachments(ctx, task)
}
