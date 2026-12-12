package store

import "github.com/menkar-dev/doska/internal/issue"

// Арифметика ранга живёт в internal/issue; тесты хранилища зовут её прежними именами.
const (
	rankMaxLen      = issue.RankMaxLen
	rankAppendWidth = issue.RankAppendWidth
)

func rankBetween(a, b string) string { return issue.RankBetween(a, b) }
func rankAfter(a string) string      { return issue.RankAfter(a) }
func spacedRanks(n int) []string     { return issue.SpacedRanks(n) }
