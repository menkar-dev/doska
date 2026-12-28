//go:build !prod

package workflow

func SeamFlow(trans []Transition, sts ...WStatus) *Workflow {
	return &Workflow{Statuses: sts, Transitions: trans}
}
