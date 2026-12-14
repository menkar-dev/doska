package issue

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// ProjectInput — создание и правка проекта; nil-поля не трогаются.
type ProjectInput struct {
	Key        string  `json:"key"`
	Prefix     *string `json:"prefix"` // пусто при создании — выводится из ключа
	Name       *string `json:"name"`
	Color      *string `json:"color"`
	WorkflowID int64   `json:"workflow_id"`
	Author     string  `json:"author"`
}

// ProjectReads — чтения сценариев проектов.
type ProjectReads interface {
	// ProjectDetail — строка проекта; found == false, если проекта нет.
	ProjectDetail(ctx context.Context, key string) (d ProjectDetail, found bool, err error)
	// UsedPrefixes — префиксы других проектов и прежние префиксы, которые нельзя занимать (история ключей).
	UsedPrefixes(ctx context.Context, key string) (others, retired []string, err error)
	// PrefixOwner — проект с таким префиксом, кроме except.
	PrefixOwner(ctx context.Context, prefix, except string) (key string, found bool)
	// ProjectTasks — задачи проекта по номеру; openOnly — только незакрытые.
	ProjectTasks(ctx context.Context, project string, openOnly bool) ([]Ref, error)
	// TaskLabels — подписи задач для текста журнала настроек.
	TaskLabels(ctx context.Context, ids []int64) string
	// OtherLinked — задачи за пределами проекта, связанные с task.
	OtherLinked(ctx context.Context, task int64, project string) ([]int64, error)
	// ProjectTaskCount — сколько задач в проекте; ошибка чтения — 0.
	ProjectTaskCount(ctx context.Context, project string) int
}

// ProjectWrites — записи сценариев проектов.
type ProjectWrites interface {
	InsertProject(ctx context.Context, key, name, color string, workflow int64, prefix string) error
	SaveProject(ctx context.Context, key, name, color, prefix string) error
	// RetireKeys кладёт прежние ключи задач проекта в историю ключей: они остаются искомыми.
	RetireKeys(ctx context.Context, project, prefix string) error
	SetArchived(ctx context.Context, key string) error
	SetProjectWorkflow(ctx context.Context, project string, wid int64) error
	// Restore достаёт проект из архива; false — он не был в архиве или его нет.
	Restore(ctx context.Context, key string) (bool, error)
	// Удаление проекта по частям, в порядке вызова: задачи, строка проекта, срезы потока, настройки чеклистов и доски.
	RemoveProjectTasks(ctx context.Context, key string) error
	RemoveProject(ctx context.Context, key string) error
	RemoveFlowDaily(ctx context.Context, key string) error
	DropChecklistProject(ctx context.Context, key string) error
	DropBoardSettings(ctx context.Context, key string) error
}

// ProjectSubject — адресат записи журнала настроек о проекте.
func ProjectSubject(key string) string { return "project:" + key }

// pickPrefix — префикс для проекта key: заданный (проверенный и свободный) или выведенный из ключа. Занятым
// считается и префикс из истории ключей, кроме текущего префикса самого проекта: иначе прежний ключ TSK-3
// стал бы находить задачу другого проекта.
func pickPrefix(ctx context.Context, tx ProjectReads, key string, want *string) (string, error) {
	others, retired, err := tx.UsedPrefixes(ctx, key)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, p := range others {
		taken[p] = true
	}
	for _, p := range retired {
		taken[p] = true
	}
	if want == nil || strings.TrimSpace(*want) == "" {
		return DerivePrefix(key, taken), nil
	}
	v, err := NormPrefix(*want)
	if err != nil {
		return "", err
	}
	if taken[v] {
		if other, ok := tx.PrefixOwner(ctx, v, key); ok {
			return "", i18n.Conflict("err.conflict.prefix_taken", v, other)
		}
		return "", i18n.Conflict("err.conflict.prefix_used", v, v)
	}
	return v, nil
}

var rePrefix = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

// DerivePrefix придумывает префикс из ключа проекта: из нескольких слов — первые буквы (parent-app → PA),
// из одного — первая буква и следующие согласные (taskboard → TSK), иначе первые три буквы. Занятый — с цифрой.
func DerivePrefix(projectKey string, taken map[string]bool) string {
	words := strings.FieldsFunc(strings.ToUpper(projectKey), func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
	var p string
	switch {
	case len(words) == 0:
		p = "PR"
	case len(words) > 1:
		for _, w := range words {
			if len(p) < 4 && w[0] >= 'A' && w[0] <= 'Z' {
				p += w[:1]
			}
		}
	default:
		w := words[0]
		if w[0] >= 'A' && w[0] <= 'Z' {
			p = w[:1]
			for _, c := range w[1:] {
				if len(p) == 3 {
					break
				}
				if c >= 'B' && c <= 'Z' && !strings.ContainsRune("EIOUY", c) {
					p += string(c)
				}
			}
			if len(p) < 3 {
				p = w[:min(3, len(w))]
			}
		}
	}
	if len(p) < 2 || !rePrefix.MatchString(p) {
		p = "PR" + p
		p = strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, p)
		if len(p) > 6 {
			p = p[:6]
		}
	}
	base, out := p, p
	for i := 2; taken[out]; i++ {
		out = base + strconv.Itoa(i)
	}
	taken[out] = true
	return out
}

// NormPrefix — префикс от пользователя: заглавные латинские буквы и цифры, 2–10 символов, с буквы.
func NormPrefix(v string) (string, error) {
	v = strings.ToUpper(strings.TrimSpace(v))
	if !rePrefix.MatchString(v) {
		return "", i18n.Invalid("err.type.prefix", v)
	}
	return v, nil
}

// CreateProject заводит проект и возвращает его ключ; проект перечитывает вызывающий.
func CreateProject(ctx context.Context, r AdminRepo, in ProjectInput) (string, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return "", err
	}
	key := strings.TrimSpace(in.Key)
	if !reProjectKey.MatchString(key) {
		return "", i18n.Invalid("err.project.key", key)
	}
	name := key
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		name = *in.Name
	}
	name, err := CheckName(i18n.Key("err.w.project_name"), name, 80)
	if err != nil {
		return "", err
	}
	color := ""
	if in.Color != nil {
		if color, err = NormColor(*in.Color); err != nil {
			return "", err
		}
	}
	err = r.Write(ctx, func(tx AdminTx) error {
		wf := tx.WorkflowTx()
		wid := in.WorkflowID
		if wid == 0 {
			if wid, err = wf.DefaultWorkflowID(ctx); err != nil {
				return err
			}
		}
		w, err := LoadWorkflow(ctx, wf, wid)
		if err != nil {
			return err
		}
		if _, found, _ := tx.ProjectDetail(ctx, key); found {
			return i18n.Conflict("err.conflict.project_exists", key)
		}
		prefix, err := pickPrefix(ctx, tx, key, in.Prefix)
		if err != nil {
			return err
		}
		if err := tx.InsertProject(ctx, key, name, color, wid, prefix); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, ProjectSubject(key), Ev("au.project_created", name, prefix, w.Name))
	})
	return key, err
}

// UpdateProject правит имя, цвет и префикс ключей проекта.
func UpdateProject(ctx context.Context, r AdminRepo, key string, in ProjectInput) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx AdminTx) error {
		d, found, err := tx.ProjectDetail(ctx, key)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.project", key)
		}
		name, color, prefix := d.Name, d.Color, d.Prefix
		var changes []i18n.M
		if in.Name != nil {
			v, err := CheckName(i18n.Key("err.w.project_name"), *in.Name, 80)
			if err != nil {
				return err
			}
			if v != name {
				changes = append(changes, Ev("ev.name_change", name, v))
				name = v
			}
		}
		if in.Color != nil {
			v, err := NormColor(*in.Color)
			if err != nil {
				return err
			}
			if v != color {
				changes = append(changes, Ev("ev.color_change", OptStr(color), OptStr(v)))
				color = v
			}
		}
		if in.Prefix != nil && strings.TrimSpace(*in.Prefix) == "" {
			return i18n.Invalid("err.project.empty_prefix", OptStr(prefix))
		}
		if in.Prefix != nil && strings.ToUpper(strings.TrimSpace(*in.Prefix)) != prefix {
			if d.Archived {
				return i18n.Invalid("err.project.prefix_archived", key)
			}
			v, err := pickPrefix(ctx, tx, key, in.Prefix)
			if err != nil {
				return err
			}
			// Прежние ключи задач остаются искомыми: TSK-3 после смены на TB всё ещё находит ту же задачу.
			if prefix != "" {
				if err := tx.RetireKeys(ctx, key, prefix); err != nil {
					return err
				}
			}
			changes = append(changes, Ev("au.proj_prefix", OptStr(prefix), v))
			prefix = v
		}
		if len(changes) == 0 {
			return nil
		}
		if err := tx.SaveProject(ctx, key, name, color, prefix); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, ProjectSubject(key), Ev("au.project_changed", Join(changes...)))
	})
}

// ArchiveProject прячет проект. Открытые задачи — только с подтверждением: их статусы не меняются, но с
// доски и из бэклога они уйдут.
func ArchiveProject(ctx context.Context, r AdminRepo, key string, confirm bool, author string) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx AdminTx) error {
		d, found, err := tx.ProjectDetail(ctx, key)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.project", key)
		}
		if d.Archived {
			return nil
		}
		open, err := tx.ProjectTasks(ctx, key, true)
		if err != nil {
			return err
		}
		if len(open) > 0 && !confirm {
			return NewConfirmError(open, len(open), "err.project.archive_confirm", key, len(open))
		}
		if err := tx.SetArchived(ctx, key); err != nil {
			return err
		}
		var tail any = ""
		if len(open) > 0 {
			ids := make([]int64, len(open))
			for i, t := range open {
				ids[i] = t.ID
			}
			tail = Ev("au.proj_open_tail", tx.TaskLabels(ctx, ids))
		}
		return tx.Audit(ctx, author, ProjectSubject(key), Ev("au.project_archived", tail))
	})
}

// UnarchiveProject возвращает проект из архива.
func UnarchiveProject(ctx context.Context, r AdminRepo, key, author string) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx AdminTx) error {
		restored, err := tx.Restore(ctx, key)
		if err != nil {
			return err
		}
		if !restored {
			if _, found, _ := tx.ProjectDetail(ctx, key); !found {
				return i18n.NotFound("err.nf.project", key)
			}
			return nil
		}
		return tx.Audit(ctx, author, ProjectSubject(key), Ev("au.project_restored"))
	})
}

// DeleteProject удаляет проект. С задачами — только если confirmTasks совпадает с их числом: задачи
// удаляются вместе с журналом, связи с другими задачами снимаются, и тем пишется событие.
func DeleteProject(ctx context.Context, r AdminRepo, key string, confirmTasks int, author string) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	if r.HasBackup() {
		n := r.Reads().ProjectTaskCount(ctx, key)
		if n > 0 && n == confirmTasks { // без подтверждения откажем ниже — снимок не нужен
			if err := r.Backup(ctx); err != nil {
				return i18n.NewMsg(nil, "err.backup.before_delete", []any{i18n.Nested(err)})
			}
		}
	}
	author = AuthorOr(author)
	return r.Write(ctx, func(tx AdminTx) error {
		d, found, err := tx.ProjectDetail(ctx, key)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.project", key)
		}
		tasks, err := tx.ProjectTasks(ctx, key, false)
		if err != nil {
			return err
		}
		if len(tasks) > 0 && confirmTasks != len(tasks) {
			return NewConfirmError(tasks, len(tasks), "err.project.delete_confirm", key, len(tasks), len(tasks))
		}
		for _, t := range tasks {
			others, err := tx.OtherLinked(ctx, t.ID, key)
			if err != nil {
				return err
			}
			for _, o := range others {
				if err := tx.Emit(ctx, &EntryAppended{Task: o, Author: author, Touch: true,
					Event: Ev("ev.link_removed", Ev("ev.lk.project_deleted", int(t.ID), t.Title, key))}); err != nil {
					return err
				}
			}
		}
		for _, rm := range []func(context.Context, string) error{tx.RemoveProjectTasks, tx.RemoveProject, tx.RemoveFlowDaily, tx.DropChecklistProject, tx.DropBoardSettings} {
			if err := rm(ctx, key); err != nil {
				return err
			}
		}
		return tx.Audit(ctx, author, ProjectSubject(key), Ev("au.project_deleted", d.Name, len(tasks)))
	})
}
