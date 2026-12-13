//go:build testkit

package workflow

func RoleWF(sts ...WStatus) *Workflow { return &Workflow{Statuses: sts} }
