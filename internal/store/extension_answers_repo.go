package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

type extensionAnswers struct{ q *sql.DB }

func (s *Store) ExtensionAnswers() issue.ExtensionAnswers { return extensionAnswers{s.DB} }

type answerJSON struct {
	N         int    `json:"n"`
	Extension string `json:"extension"`
	At        string `json:"at"`
	Who       string `json:"who"`
	Task      int64  `json:"task_id"`
	From      string `json:"from_key"`
	To        string `json:"to_key"`
	Answer    string `json:"answer"`
	Took      int64  `json:"took_us"`
}

func (r extensionAnswers) AddExtensionAnswers(ctx context.Context, list []issue.ExtensionAnswer, keep int) error {
	rows, ids := make([]answerJSON, len(list)), map[string]bool{}
	for i, a := range list {
		rows[i] = answerJSON{i, a.Extension, a.At, a.Who, a.Task, a.From, a.To, a.Kind, a.Took.Microseconds()}
		ids[a.Extension] = true
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	// the join: an extension may have been removed since
	if _, err := r.q.ExecContext(ctx, `INSERT INTO extension_answers(extension, at, who, task_id, from_key, to_key, answer, took_us)
		SELECT e.id, x.at, x.who, x.task_id, x.from_key, x.to_key, x.answer, x.took_us
		FROM jsonb_to_recordset(CAST(? AS jsonb)) AS x(n int, extension text, at timestamptz, who text, task_id bigint,
			from_key text, to_key text, answer text, took_us bigint)
		JOIN extensions e ON e.id = x.extension ORDER BY x.n`, string(b)); err != nil {
		return err
	}
	for id := range ids {
		if _, err := r.q.ExecContext(ctx, `DELETE FROM extension_answers WHERE extension = ? AND id <= (
			SELECT id FROM extension_answers WHERE extension = ? ORDER BY id DESC OFFSET ? LIMIT 1)`, id, id, keep); err != nil {
			return err
		}
	}
	return nil
}

func (r extensionAnswers) LatestExtensionAnswers(ctx context.Context, id string, limit int) ([]issue.ExtensionAnswerRow, error) {
	// #nosec G202 -- AndVis: only project keys of a checked form
	rows, err := r.q.QueryContext(ctx, `SELECT a.extension, a.at, a.who, a.task_id, a.from_key, a.to_key, a.answer, a.took_us,
			COALESCE(t.project, ''), t.seq, COALESCE(sf.label, a.from_key), COALESCE(st.label, a.to_key)
		FROM extension_answers a
		LEFT JOIN tasks t ON t.id = a.task_id`+AndVis(ctx, "t.project")+`
		LEFT JOIN task_state s ON s.task_id = t.id
		LEFT JOIN workflow_statuses sf ON sf.workflow_id = s.workflow_id AND sf.key = a.from_key
		LEFT JOIN workflow_statuses st ON st.workflow_id = s.workflow_id AND st.key = a.to_key
		WHERE a.extension = ? ORDER BY a.id DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	var out []issue.ExtensionAnswerRow
	var seqs []sql.NullInt64
	for rows.Next() {
		var a issue.ExtensionAnswerRow
		var seq sql.NullInt64
		var took int64
		if err := rows.Scan(&a.Extension, &a.At, &a.Who, &a.Task, &a.From, &a.To, &a.Kind, &took, &a.Project, &seq, &a.FromLabel, &a.ToLabel); err != nil {
			rows.Close()
			return nil, err
		}
		a.Took = time.Duration(took) * time.Microsecond
		out, seqs = append(out, a), append(seqs, seq)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// after the rows are closed: a base of one connection does not answer while they are open
	numbers := projectTx{projectRepo{q: r.q}, nil, nil}
	for i := range out {
		if seqs[i].Valid {
			if out[i].Key, err = numbers.KeyOf(ctx, out[i].Project, &seqs[i].Int64); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

type extensionTrials struct{ s *Store }

func (s *Store) ExtensionTrials() issue.ExtensionTrials { return extensionTrials{s} }

type trialFacts struct {
	taskTx
	checklistRepo
	workflowRepo
	ruleReadRepo
	u taskUnit
}

var _ issue.TrialFacts = trialFacts{}

func (f trialFacts) Extensions() issue.RuleSession { return nil }

func (f trialFacts) RuleGit(ctx context.Context, task int64, project string) (issue.RuleGit, error) {
	return f.u.RuleGit(ctx, task, project)
}

func (f trialFacts) RuleFamily(ctx context.Context, task int64, parent *int64, project string) (issue.RuleFamily, error) {
	return f.u.RuleFamily(ctx, task, parent, project)
}

func (f trialFacts) RuleBoard() issue.RuleBoard { return f.u.RuleBoard() }

func (r extensionTrials) ReadTrial(ctx context.Context, fn func(issue.TrialFacts) error) error {
	tx, err := r.s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	u := newTaskUnit(r.s, tx)
	return fn(trialFacts{r.s.taskTx(tx, tx), checklistRepo{q: tx}, workflowRepo{q: tx}, ruleReadRepo{tx, r.s.Now}, u})
}
