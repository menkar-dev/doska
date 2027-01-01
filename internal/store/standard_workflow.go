package store

// The process a new board starts with (step 4 of the migrations).

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"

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

// The position of a status is its index.
type stdWorkflow struct {
	Name        string              `json:"name"`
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

// Only a board that is being created gets the process: fresh_init marks it, see freshStepPG.
func applyStandardWorkflow(tx pgxRunner) error {
	fresh, err := tx.column(`SELECT 'x' WHERE to_regclass('public.fresh_init') IS NOT NULL`)
	if err != nil || len(fresh) == 0 {
		return err
	}
	w, err := loadStandardWorkflow()
	if err != nil {
		return err
	}
	if err := tx.exec(`DELETE FROM workflow_statuses WHERE workflow_id = 1`); err != nil {
		return err
	}
	for _, s := range w.Statuses {
		var wip any
		if s.WIP > 0 {
			wip = s.WIP
		}
		if err := tx.exec(`INSERT INTO workflow_statuses (workflow_id, key, label, color, category, wip, pos, waits_owner, queue)
			VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)`,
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

// the triggers move flow_rev
func standardWorkflowPG(ctx context.Context, tx pgx.Tx) error {
	return applyStandardWorkflow(pgxRunner{ctx, tx})
}
