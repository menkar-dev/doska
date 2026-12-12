package store

import (
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Чтения, на которых сценарий создания принимает решения; сами решения — в internal/issue.

func (t issueTx) ProjectWritable(project string) error { return projectWritable(t.tx, project) }

func (t issueTx) Workflow(project string) (*workflow.Workflow, error) {
	return workflowOf(t.tx, project)
}

func (t issueTx) NormType(v string) (string, error) { return NormType(v) }

func (t issueTx) DefaultChildType(parent int64) (string, error) {
	return defaultChildType(t.tx, parent)
}

func (t issueTx) NextSeq(project string) (*int64, error) { return nextSeq(t.tx, project) }

func (t issueTx) ResolveVersion(project, ref string) (*int64, error) {
	return resolveVersion(t.tx, project, ref)
}

func (t issueTx) OpenVersion(id *int64) error { return openVersion(t.tx, id) }

func (t issueTx) ResolveSprint(ref string) (*int64, error) { return resolveSprint(t.tx, ref) }

func (t issueTx) SprintEnterStatus(w *workflow.Workflow, status, category string, sprint *int64) (string, error) {
	return SprintMoveStatus(w, &Task{Status: status, Category: category}, sprint)
}

func (t issueTx) CheckTransition(ack bool, warned *[]string, project, from, to string, handle any) ([]i18n.M, error) {
	return checkTransition(t.tx, ack, warned, project, "{}", from, to, handle)
}

func (t issueTx) Author(a string) string { return authorOr(a) }
