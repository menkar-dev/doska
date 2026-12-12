package store

import (
	"strconv"
)

// TaskHref — адрес страницы задачи: по ключу, а без ключа (задача вне проекта) по номеру.
func TaskHref(id int64, key string) string {
	if key != "" {
		return "/browse/" + key
	}
	return "/browse/" + strconv.FormatInt(id, 10)
}
