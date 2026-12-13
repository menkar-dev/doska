//go:build testkit

package workflow

// шов начального статуса и статусов входа/выхода из спринта.

func SeamFlow(trans []Transition, sts ...WStatus) *Workflow {
	return &Workflow{Statuses: sts, Transitions: trans}
}
