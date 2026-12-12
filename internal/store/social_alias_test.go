package store

import "github.com/menkar-dev/doska/internal/issue"

// Разбор длительности живёт в internal/issue; тесты хранилища зовут его прежним именем.
func parseDuration(s string) (int, error) { return issue.ParseDuration(s) }
