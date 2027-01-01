package intake

import (
	"math"
	"strconv"
	"strings"
)

var priorities = map[string]string{
	"highest": "P0", "blocker": "P0", "p0": "P0",
	"high": "P1", "critical": "P1", "p1": "P1",
	"medium": "P2", "major": "P2", "normal": "P2", "p2": "P2",
	"low": "P3", "lowest": "P3", "minor": "P3", "trivial": "P3", "p3": "P3",
}

// known is false for an unfamiliar value, and P2 is suggested
func Priority(v string) (p string, known bool) {
	if p, ok := priorities[strings.ToLower(strings.TrimSpace(v))]; ok {
		return p, true
	}
	return "P2", strings.TrimSpace(v) == ""
}

var types = map[string]string{
	"task": "task", "bug": "bug", "story": "story", "epic": "epic", "subtask": "subtask", "sub-task": "subtask",
	"initiative": "epic", "new feature": "story", "improvement": "task", "defect": "bug",
	"задача": "task", "баг": "bug", "ошибка": "bug", "история": "story", "эпик": "epic", "подзадача": "subtask",
}

func Type(v string) string {
	if t, ok := types[strings.ToLower(strings.TrimSpace(v))]; ok {
		return t
	}
	return "task"
}

// allowed is ascending: the next larger one; empty above the largest, for zero and for non-numbers
func Estimate(v string, allowed []int) string {
	n, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(v), ",", "."), 64)
	if err != nil || math.IsNaN(n) || n <= 0 {
		return ""
	}
	for _, a := range allowed {
		if n <= float64(a) {
			return strconv.Itoa(a)
		}
	}
	return ""
}
