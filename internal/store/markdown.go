package store

import "github.com/menkar-dev/doska/internal/issue"

// TaskHref — адрес страницы задачи: по ключу, а без ключа (задача вне проекта) по номеру.
func TaskHref(id int64, key string) string { return issue.TaskHref(id, key) }
