package store

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// effectPorts — записи журнала и чтения блокеров для обработчиков эффектов (issue.Effects): какие записи
// писать и кого уведомлять, решает internal/issue, здесь они только ложатся в базу той же транзакцией.
type effectPorts struct {
	s  *Store
	tx *sql.Tx
}

// effects — обработчики эффектов над транзакцией tx.
func (s *Store) effects(tx *sql.Tx) *issue.Effects { return issue.NewEffects(effectPorts{s, tx}) }

func (p effectPorts) AppendEvent(ctx context.Context, task int64, author string, e i18n.M) (int64, error) {
	return p.s.entryTx(p.tx).AppendEvent(ctx, task, author, e)
}

func (p effectPorts) AppendComment(ctx context.Context, task int64, author, text string) (int64, error) {
	return p.s.entryTx(p.tx).AppendComment(ctx, task, author, text)
}

func (p effectPorts) NotifyMention(ctx context.Context, who string, task, entry int64) error {
	return p.s.notificationTx(p.tx).Mention(ctx, who, task, entry)
}

func (p effectPorts) NotifyWatch(ctx context.Context, who string, task, entry int64) error {
	return p.s.notificationTx(p.tx).Watch(ctx, who, task, entry)
}

func (p effectPorts) TouchTask(ctx context.Context, task int64) error {
	return p.s.taskTx(p.tx, p.tx).Touch(ctx, task)
}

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

func (p effectPorts) OpenBlockers(ctx context.Context, task int64) ([]int64, error) {
	return openBlockersTx(ctx, p.tx, task)
}

func (p effectPorts) BlockerFacts(ctx context.Context, blocker int64) issue.BlockerFacts {
	return blockerFacts{p.tx, blocker}
}

// blockerFacts — названия блокера для событий зависимых; читаются, когда понадобились.
type blockerFacts struct {
	q  Querier
	id int64
}

func (f blockerFacts) State(ctx context.Context) (issue.St, error) {
	var wf int64
	var key, label string
	if err := f.q.QueryRowContext(ctx, `SELECT st.workflow_id, t.status, st.label FROM task_state st JOIN tasks t ON t.id = st.task_id WHERE st.task_id = ?`, f.id).Scan(&wf, &key, &label); err != nil {
		return issue.St{}, err
	}
	return issue.St{WF: wf, Key: key, Lab: label}, nil
}

func (f blockerFacts) Name(ctx context.Context) string { return blockerName(ctx, f.q, f.id) }

func (f blockerFacts) Label(ctx context.Context) string { return taskLabel(ctx, f.q, f.id) }

func (f blockerFacts) Labels(ctx context.Context, ids []int64) string {
	return labelList(ctx, f.q, ids)
}

// blockerName — «KEY Название» (без ключа — «#номер Название») для событий.
func blockerName(ctx context.Context, q Querier, id int64) string {
	key, title, ok := TaskInfo(ctx, q, id)
	if !ok {
		return "#" + strconv.FormatInt(id, 10)
	}
	if key == "" {
		key = "#" + strconv.FormatInt(id, 10)
	}
	return key + " " + ShortTitle(title)
}
