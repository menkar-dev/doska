package store

import "github.com/menkar-dev/doska/internal/issue"

const (
	rankMaxLen      = issue.RankMaxLen
	rankAppendWidth = issue.RankAppendWidth
)

func rankBetween(a, b string) string { return issue.RankBetween(a, b) }
func rankAfter(a string) string      { return issue.RankAfter(a) }
func spacedRanks(n int) []string     { return issue.SpacedRanks(n) }
