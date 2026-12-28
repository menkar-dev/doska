package store

import "github.com/menkar-dev/doska/internal/issue"

func parseDuration(s string) (int, error) { return issue.ParseDuration(s) }
