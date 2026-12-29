package store

// Форма живой доски (шаг №4); достраивает посев, только если процесс №1 не правили.

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

//go:embed standard_workflow.json
var standardWorkflowJSON []byte

type stdStatus struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Color      string `json:"color"`
	Category   string `json:"category"`
	WIP        int    `json:"wip"`
	Pos        int    `json:"pos"`
	Queue      bool   `json:"queue"`
	WaitsOwner bool   `json:"waits_owner"`
}

// Untouched — отпечаток начального посева; позиция статуса = индекс.
type stdWorkflow struct {
	Name        string              `json:"name"`
	Untouched   []stdStatus         `json:"untouched"`
	Statuses    []stdStatus         `json:"statuses"`
	Transitions map[string][]string `json:"transitions"`
}

func loadStandardWorkflow() (stdWorkflow, error) {
	var w stdWorkflow
	if err := json.Unmarshal(standardWorkflowJSON, &w); err != nil {
		return w, fmt.Errorf("standard_workflow.json: %w", err)
	}
	for i := range w.Statuses {
		w.Statuses[i].Pos = i
	}
	return w, nil
}

// Все колонки, по которым посев сравнивается с правкой руками.
func stdFingerprint(s stdStatus) string {
	wo, q := 0, 0
	if s.WaitsOwner {
		wo = 1
	}
	if s.Queue {
		q = 1
	}
	return fmt.Sprintf("%s|%s|%s|%s|%d|%d|%d|%d", s.Key, s.Label, s.Color, s.Category, s.WIP, s.Pos, wo, q)
}

func standardWorkflowUntouched(tx pgxRunner, w stdWorkflow) (bool, error) {
	names, err := tx.column(`SELECT name FROM workflows WHERE id = 1`)
	if err != nil || len(names) != 1 || names[0] != w.Name {
		return false, err
	}
	n, err := tx.column(`SELECT CAST(count(*) AS TEXT) FROM workflow_transitions WHERE workflow_id = 1`)
	if err != nil || len(n) != 1 || n[0] != "0" {
		return false, err
	}
	got, err := tx.column(`SELECT key || '|' || label || '|' || color || '|' || category || '|' || CAST(COALESCE(wip, 0) AS TEXT)
		|| '|' || CAST(pos AS TEXT) || '|' || CAST(CAST(waits_owner AS INTEGER) AS TEXT) || '|' || CAST(CAST(queue AS INTEGER) AS TEXT)
		FROM workflow_statuses WHERE workflow_id = 1`)
	if err != nil {
		return false, err
	}
	want := make([]string, 0, len(w.Untouched))
	for _, s := range w.Untouched {
		want = append(want, stdFingerprint(s))
	}
	sort.Strings(got)
	sort.Strings(want)
	return strings.Join(got, "\n") == strings.Join(want, "\n"), nil
}

// Идемпотентна: после неё отпечаток уже не совпадает с посевом.
func applyStandardWorkflow(tx pgxRunner) error {
	w, err := loadStandardWorkflow()
	if err != nil {
		return err
	}
	ok, err := standardWorkflowUntouched(tx, w)
	if err != nil || !ok {
		return err
	}
	for _, s := range w.Statuses {
		var wip any
		if s.WIP > 0 {
			wip = s.WIP
		}
		if err := tx.exec(`UPDATE workflow_statuses SET label = ?, color = ?, category = ?, wip = ?, pos = ?, waits_owner = ?, queue = ?
			WHERE workflow_id = 1 AND key = ?`,
			s.Label, s.Color, s.Category, wip, s.Pos, s.WaitsOwner, s.Queue, s.Key); err != nil {
			return err
		}
		if err := tx.exec(`INSERT INTO workflow_statuses (workflow_id, key, label, color, category, wip, pos, waits_owner, queue)
			VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			s.Key, s.Label, s.Color, s.Category, wip, s.Pos, s.WaitsOwner, s.Queue); err != nil {
			return err
		}
	}
	for _, s := range w.Statuses {
		for _, to := range w.Transitions[s.Key] {
			if err := tx.exec(`INSERT INTO workflow_transitions (workflow_id, from_key, to_key) VALUES (1, ?, ?)`, s.Key, to); err != nil {
				return err
			}
		}
	}
	return tx.exec(`INSERT INTO audit (at, author, subject, text) VALUES (now(), 'миграция', 'workflow:1',
		'Процесс «Standard» доведён до формы живой доски: 9 статусов с флагами и WIP, 35 переходов (DOSKA-144)')`)
}

func verifyStandardWorkflow(tx pgxRunner) error {
	w, err := loadStandardWorkflow()
	if err != nil {
		return err
	}
	got, err := tx.column(`SELECT key || '|' || label || '|' || color || '|' || category || '|' || CAST(COALESCE(wip, 0) AS TEXT)
		|| '|' || CAST(pos AS TEXT) || '|' || CAST(CAST(waits_owner AS INTEGER) AS TEXT) || '|' || CAST(CAST(queue AS INTEGER) AS TEXT)
		FROM workflow_statuses WHERE workflow_id = 1`)
	if err != nil {
		return err
	}
	var want []string
	for _, s := range w.Statuses {
		want = append(want, stdFingerprint(s))
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		return fmt.Errorf("statuses:\n got %q\nwant %q", got, want)
	}
	gt, err := tx.column(`SELECT from_key || '>' || to_key FROM workflow_transitions WHERE workflow_id = 1`)
	if err != nil {
		return err
	}
	var wt []string
	for from, tos := range w.Transitions {
		for _, to := range tos {
			wt = append(wt, from+">"+to)
		}
	}
	sort.Strings(gt)
	sort.Strings(wt)
	if strings.Join(gt, "\n") != strings.Join(wt, "\n") {
		return fmt.Errorf("transitions: got %d, want %d", len(gt), len(wt))
	}
	return nil
}

func (r pgxRunner) column(q string, args ...any) ([]string, error) {
	rows, err := r.rows(q, args...)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, row := range rows {
		out = append(out, migStr(row[0]))
	}
	return out, nil
}

// flow_rev сдвигают триггеры.
func standardWorkflowPG(ctx context.Context, tx pgx.Tx) error {
	return applyStandardWorkflow(pgxRunner{ctx, tx})
}
