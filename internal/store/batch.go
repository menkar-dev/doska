package store

import "strings"

// batchRows per insert keeps 15 columns within the parameter limit.
const batchRows = 500

func valuesRows(rows, cols int) string {
	one := "(" + marks(cols) + ")"
	return strings.TrimSuffix(strings.Repeat(one+",", rows), ",")
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func int64Args(head any, ids []int64) []any {
	args := make([]any, 0, len(ids)+1)
	if head != nil {
		args = append(args, head)
	}
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}
