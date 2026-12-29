package service

import (
	"context"
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// The issue changes hands right after the check that rested on it.
type handOver struct {
	issue.Repo
	do func()
}

func (r handOver) CheckUpdate(ctx context.Context, id int64, p issue.Patch) error {
	err := r.Repo.CheckUpdate(ctx, id, p)
	r.do()
	return err
}

type handOverTasks struct {
	issue.TaskProjects
	do func()
}

func (r handOverTasks) Assignee(ctx context.Context, id int64) (string, int64, error) {
	name, user, err := r.TaskProjects.Assignee(ctx, id)
	r.do()
	return name, user, err
}

func TestAssigneeChangedBetweenCheckAndWrite(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	store.Must(t, err)
	ctx := t.Context()
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "inf", Author: "test"})))
	for _, q := range []string{
		`INSERT INTO users(id, username, author, name, created_at) VALUES (71, 'ivy', 'ivy', '', '2026-01-01T00:00:00.000Z')`,
		`INSERT INTO project_role_members(project, user_id, role) VALUES ('inf', 71, 'viewer')`,
		`INSERT INTO scheme_grants(scheme_id, permission, role)
			SELECT id, p, '@assignee' FROM permission_schemes, (SELECT 'edit' AS p UNION SELECT 'comment') x
			WHERE true ON CONFLICT DO NOTHING`,
	} {
		_, err := st.DB.Exec(q)
		store.Must(t, err)
	}
	p, err := issue.PrincipalFor(ctx, st.PermissionRepo(), &issue.User{ID: 71, Username: "ivy", Author: "ivy"})
	store.Must(t, err)
	as := issue.WithWriter(ctx, p)
	id := store.Mk(t, st, "mine", func(n *store.NewTask) { n.Project, n.Assignee = "inf", "ivy" })
	give := func(to string) func() {
		return func() {
			_, err := st.DB.Exec(`UPDATE tasks SET assignee = ? WHERE id = ?`, to, id)
			store.Must(t, err)
		}
	}
	repo := issue.NewRepo(st.TaskUnits(), issue.TaskAccess{Tasks: st.TaskRepo(), Rights: principalAccess{}})
	title := "new"
	patch := issue.Patch{Title: &title}

	if _, err := issue.Update(as, handOver{repo, give("somebody")}, id, patch, nil); !errors.Is(err, i18n.ErrForbidden) {
		t.Errorf("update after the hand-over: %v", err)
	}
	give("ivy")()
	comments := NewCommentService(st.EntryRepo(), st.CommentUnits(), handOverTasks{st.TaskRepo(), give("somebody")},
		st.ProjectRepo(), st, principalAccess{})
	if _, err := comments.Add(as, id, "ivy", "late"); !errors.Is(err, i18n.ErrForbidden) {
		t.Errorf("comment after the hand-over: %v", err)
	}
	var written int
	store.Must(t, st.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE title = 'new'
		OR EXISTS (SELECT 1 FROM entries WHERE task_id = tasks.id AND text = 'late')`).Scan(&written))
	if written != 0 {
		t.Error("something was written")
	}
	give("ivy")()
	if _, err := issue.Update(as, repo, id, patch, nil); err != nil {
		t.Errorf("own issue: %v", err)
	}
}
