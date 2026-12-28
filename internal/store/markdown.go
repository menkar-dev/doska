package store

import "github.com/menkar-dev/doska/internal/issue"

func TaskHref(id int64, key string) string { return issue.TaskHref(id, key) }
