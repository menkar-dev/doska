package issue

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// ProjectSubject — адресат записи журнала настроек о проекте.
func ProjectSubject(key string) string { return "project:" + key }

// pickPrefix — префикс для проекта key: заданный (проверенный и свободный) или выведенный из ключа. Занятым
// считается и префикс из истории ключей, кроме текущего префикса самого проекта: иначе прежний ключ TSK-3
// стал бы находить задачу другого проекта.
func pickPrefix(ctx context.Context, tx interface {
	UsedPrefixes(ctx context.Context, key string) (others, retired []string, err error)
	PrefixOwner(ctx context.Context, prefix, except string) (key string, found bool)
}, key string, want *string) (string, error) {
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
		if other, ok := tx.PrefixOwner(ctx, v, key); ok && CanSee(ctx, other) {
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
	err = r.Write(ctx, func(atx AdminTx) error {
		wf, tx := atx.WorkflowTx(), atx.ProjectTx()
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
		if err := insertProject(ctx, tx, key, name, color, wid, prefix); err != nil {
			return err
		}
		return atx.Audit(ctx, in.Author, ProjectSubject(key), Ev("au.project_created", name, prefix, w.Name))
	})
	return key, err
}

// insertProject пишет проект и участников по умолчанию, как при переносе прав: владелец — администратор, агенты —
// разработчики.
func insertProject(ctx context.Context, tx ProjectTx, key, name, color string, wid int64, prefix string) error {
	if err := tx.InsertProject(ctx, key, name, color, wid, prefix); err != nil {
		return err
	}
	if err := tx.AddKindMembers(ctx, key, KindOwner, RoleKeyAdministrator); err != nil {
		return err
	}
	return tx.AddKindMembers(ctx, key, KindAgent, RoleKeyDeveloper)
}

// UpdateProject правит имя, цвет и префикс ключей проекта.
func UpdateProject(ctx context.Context, r AdminRepo, key string, in ProjectInput) error {
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.ProjectTx()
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
				if err := atx.RetireKeys(ctx, key, prefix); err != nil {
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
		return atx.Audit(ctx, in.Author, ProjectSubject(key), Ev("au.project_changed", Join(changes...)))
	})
}

// ArchiveProject прячет проект. Открытые задачи — только с подтверждением: их статусы не меняются, но с
// доски и из бэклога они уйдут.
func ArchiveProject(ctx context.Context, r AdminRepo, key string, confirm bool, author string) error {
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.ProjectTx()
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
		return atx.Audit(ctx, author, ProjectSubject(key), Ev("au.project_archived", tail))
	})
}

// UnarchiveProject возвращает проект из архива.
func UnarchiveProject(ctx context.Context, r AdminRepo, key, author string) error {
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.ProjectTx()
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
		return atx.Audit(ctx, author, ProjectSubject(key), Ev("au.project_restored"))
	})
}

// DeleteProject удаляет проект. С задачами — только если confirmTasks совпадает с их числом: задачи
// удаляются вместе с журналом, связи с другими задачами снимаются, и тем пишется событие.
func DeleteProject(ctx context.Context, repo ProjectRepo, r AdminRepo, key string, confirmTasks int, author string) error {
	if r.HasBackup() {
		n := repo.ProjectTaskCount(ctx, key)
		if n > 0 && n == confirmTasks { // без подтверждения откажем ниже — снимок не нужен
			if err := r.Backup(ctx); err != nil {
				return i18n.NewMsg(nil, "err.backup.before_delete", []any{i18n.Nested(err)})
			}
		}
	}
	author = AuthorOr(author)
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.ProjectTx()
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
		if err := purgeProject(ctx, atx, key, tasks, author); err != nil {
			return err
		}
		return atx.Audit(ctx, author, ProjectSubject(key), Ev("au.project_deleted", d.Name, len(tasks)))
	})
}

// purgeProject — проект с задачами tasks и всеми настройками уходит целиком; задачам других проектов, связанным с
// ними, пишется событие о снятой связи.
func purgeProject(ctx context.Context, atx AdminTx, key string, tasks []Ref, author string) error {
	tx := atx.ProjectTx()
	for _, t := range tasks {
		others, err := tx.OtherLinked(ctx, t.ID, key)
		if err != nil {
			return err
		}
		for _, o := range others {
			if err := atx.Emit(ctx, &EntryAppended{Task: o, Author: author, Touch: true,
				Event: Ev("ev.link_removed", Ev("ev.lk.project_deleted", int(t.ID), t.Title, key))}); err != nil {
				return err
			}
		}
	}
	for _, rm := range []func(context.Context, string) error{atx.RemoveProjectTasks, tx.RemoveProject, tx.RemoveFlowDaily, tx.DropChecklistProject, tx.DropBoardSettings} {
		if err := rm(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// Настройки проекта: панель Backlog на доске и списки DoR/DoD. Права проверяет сервис.

func requireProject(ctx context.Context, q ProjectRepo, key string) error {
	ok, err := q.ProjectExists(ctx, key)
	if err != nil {
		return err
	}
	if !ok {
		return i18n.NotFound("err.nf.project", key)
	}
	return nil
}

func validateChecklist(key string, c *ChecklistCfg) error {
	c.Mode = strings.TrimSpace(c.Mode)
	if c.Mode == "" {
		c.Mode = "none"
	}
	if c.Mode != "none" && c.Mode != "warn" && c.Mode != "block" {
		return i18n.Invalid("err.checklist.mode", key, c.Mode)
	}
	return nil
}

// SetBoardSettings меняет присланные поля настройки доски проекта, остальные остаются как были.
// Чтение и запись — в одной транзакции: параллельные частичные PUT не затирают друг друга.
// Аудит — по каждому реально изменившемуся полю; нет присланных полей — отказ.
func SetBoardSettings(ctx context.Context, r AdminRepo, project string, show, collapse *bool, author string) (BoardCfg, error) {
	if show == nil && collapse == nil {
		return BoardCfg{}, i18n.Invalid("err.settings.show_backlog")
	}
	var out BoardCfg
	err := r.Write(ctx, func(atx AdminTx) error {
		tx := atx.ProjectTx()
		if err := requireProject(ctx, tx, project); err != nil {
			return err
		}
		if err := CheckProjectWritable(ctx, tx, project); err != nil {
			return err
		}
		recs, err := tx.BoardRecs(ctx)
		if err != nil {
			return err
		}
		cur := recs[project].CfgOf()
		out = cur
		if show != nil {
			out.ShowBacklog = *show
		}
		if collapse != nil {
			out.CollapseGroups = *collapse
		}
		if err := tx.PutBoardSettings(ctx, project, out); err != nil {
			return err
		}
		if out.ShowBacklog != cur.ShowBacklog || (show != nil && collapse == nil) {
			if err := atx.Audit(ctx, author, "board settings", Ev("au.board_settings", project, out.ShowBacklog)); err != nil {
				return err
			}
		}
		if out.CollapseGroups != cur.CollapseGroups {
			return atx.Audit(ctx, author, "board settings", Ev("au.board_groups", project, out.CollapseGroups))
		}
		return nil
	})
	return out, err
}

// SetChecklists заменяет настройку перечисленных полей проекта; неупомянутые остаются как были.
func SetChecklists(ctx context.Context, r AdminRepo, project string, in map[string]ChecklistCfg, author string) (map[string]ChecklistView, error) {
	var out map[string]ChecklistView
	err := r.Write(ctx, func(atx AdminTx) error {
		tx := atx.ProjectTx()
		if project == "" {
			return i18n.Invalid("err.checklist.need_project")
		}
		if err := requireProject(ctx, tx, project); err != nil {
			return err
		}
		if err := CheckProjectWritable(ctx, tx, project); err != nil {
			return err
		}
		fields, err := tx.ChecklistFieldKeys(ctx)
		if err != nil {
			return err
		}
		known := map[string]bool{}
		for _, k := range fields {
			known[k] = true
		}
		keys := make([]string, 0, len(in))
		for k := range in {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !known[k] {
				return i18n.Invalid("err.checklist.unknown_field", k, strings.Join(fields, ", "))
			}
			c := in[k]
			if err := validateChecklist(k, &c); err != nil {
				return err
			}
			if err := tx.PutChecklist(ctx, k, project, c); err != nil {
				return err
			}
			if err := atx.Audit(ctx, author, "checklist "+k, Ev("au.checklist_settings", project, c.Enabled, c.Mode)); err != nil {
				return err
			}
		}
		out, err = tx.ChecklistViews(ctx, project)
		return err
	})
	return out, err
}
