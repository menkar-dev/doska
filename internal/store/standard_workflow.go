package store

// The process a new board starts with.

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

// Runs once, when the database is created: schema.sql leaves "Standard" without statuses.
func applyStandardWorkflow(ctx context.Context, tx pgx.Tx) error {
	w, err := loadStandardWorkflow()
	if err != nil {
		return err
	}
	for _, s := range w.Statuses {
		if _, err := tx.Exec(ctx, `INSERT INTO workflow_statuses (workflow_id, key, label, color, category, wip, pos, waits_owner, queue)
			VALUES (1, $1, $2, $3, $4, NULLIF($5, 0), $6, $7, $8)`,
			s.Key, s.Label, s.Color, s.Category, s.WIP, s.Pos, s.WaitsOwner, s.Queue); err != nil {
			return err
		}
	}
	for _, s := range w.Statuses {
		for _, to := range w.Transitions[s.Key] {
			if _, err := tx.Exec(ctx, `INSERT INTO workflow_transitions (workflow_id, from_key, to_key) VALUES (1, $1, $2)`, s.Key, to); err != nil {
				return err
			}
		}
	}
	return nil
}
