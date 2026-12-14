package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Чтения обработчиков эффектов (effects.go) в транзакции записи.

// WatchTarget — исполнитель и последняя запись журнала задачи: уведомление ему идёт о ней.
func (p effectPorts) WatchTarget(ctx context.Context, task int64) (string, int64, error) {
	var assignee string
	var eid int64
	err := p.tx.QueryRowContext(ctx, `SELECT t.assignee, (SELECT MAX(id) FROM entries WHERE task_id = t.id) FROM tasks t WHERE t.id = ?`, task).Scan(&assignee, &eid)
	return assignee, eid, err
}

// Seen — имя уже встречается на доске: наблюдатель, автор записи или исполнитель.
func (p effectPorts) Seen(ctx context.Context, who string) (bool, error) {
	var x bool
	// Пользователь доски известен сразу, пока не отключён; прочие имена (агенты) — по следам на доске.
	err := p.tx.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS (SELECT 1 FROM users WHERE username = ?)
		THEN EXISTS (SELECT 1 FROM users WHERE username = ? AND disabled_at IS NULL)
		ELSE EXISTS (SELECT 1 FROM watchers WHERE who = ?) OR EXISTS (SELECT 1 FROM entries WHERE author = ?)
			OR EXISTS (SELECT 1 FROM tasks WHERE assignee = ?) END`, who, who, who, who, who).Scan(&x)
	return x, err
}

// Dependents — задачи, которые блокирует blocker, по возрастанию id.
func (p effectPorts) Dependents(ctx context.Context, blocker int64) ([]issue.Dependent, error) {
	rows, err := p.tx.QueryContext(ctx, `SELECT l.dst, ds.category, ds.project_archived FROM task_links l JOIN task_state ds ON ds.task_id = l.dst
		WHERE l.kind = '`+linkBlocks+`' AND l.src = ? ORDER BY l.dst`, blocker)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.Dependent
	for rows.Next() {
		var d issue.Dependent
		if err := rows.Scan(&d.ID, &d.Category, &d.Archived); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (f blockerFacts) State(ctx context.Context) (issue.St, error) {
	var wf int64
	var key, label string
	if err := f.q.QueryRowContext(ctx, `SELECT st.workflow_id, t.status, st.label FROM task_state st JOIN tasks t ON t.id = st.task_id WHERE st.task_id = ?`, f.id).Scan(&wf, &key, &label); err != nil {
		return issue.St{}, err
	}
	return issue.St{WF: wf, Key: key, Lab: label}, nil
}
