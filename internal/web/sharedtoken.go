package web

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
)

// SharedTokenMode — что делать с общим TASKBOARD_TOKEN в REST и MCP (TASKBOARD_SHARED_TOKEN_MODE). Подпись cookie
// интерфейса от режима не зависит: токен нужен сервису и при off.
type SharedTokenMode string

const (
	SharedOn   SharedTokenMode = "on"   // работает, записи считаются по author
	SharedWarn SharedTokenMode = "warn" // работает, каждый запрос — в лог и в учёт
	SharedOff  SharedTokenMode = "off"  // 401 с подсказкой про личный токен
)

// ParseSharedTokenMode — значение из окружения; пусто — on.
func ParseSharedTokenMode(v string) (SharedTokenMode, error) {
	switch m := SharedTokenMode(strings.ToLower(strings.TrimSpace(v))); m {
	case "":
		return SharedOn, nil
	case SharedOn, SharedWarn, SharedOff:
		return m, nil
	}
	return "", fmt.Errorf("TASKBOARD_SHARED_TOKEN_MODE=%q: ожидается on, warn или off", v)
}

func (c Config) sharedMode() SharedTokenMode {
	if c.SharedMode == "" {
		return SharedOn
	}
	return c.SharedMode
}

// sharedRefused — запрос пришёл с верным общим токеном, а режим его больше не принимает.
func (c Config) sharedRefused(r *http.Request) bool {
	if c.Token == "" || c.sharedMode() != SharedOff {
		return false
	}
	v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && equalSecret(strings.TrimSpace(v), c.Token)
}

// sharedUse — кто и чем пишет по общему токену: заполняют guard'ы, разобравшие тело, пишет в лог requireAuth.
type sharedUse struct{ authors, tools []string }

type sharedUseKey struct{}

func noteShared(ctx context.Context, author, tool string) {
	u, ok := ctx.Value(sharedUseKey{}).(*sharedUse)
	if !ok {
		return
	}
	if author = strings.TrimSpace(author); author != "" {
		u.authors = append(u.authors, author)
	}
	if tool != "" {
		u.tools = append(u.tools, tool)
	}
}

// logShared — строка лога о запросе по общему токену; %q — чтобы присланное не подделало соседнюю строку.
func (c Config) logShared(accepted bool, r *http.Request, u *sharedUse) {
	log.Printf("общий токен (принят: %t): %s %q, author %q, инструменты %q, клиент %q, %s",
		accepted, r.Method, cut(r.URL.Path, 200), cut(strings.Join(u.authors, ","), 200), cut(strings.Join(u.tools, ","), 200),
		cut(r.UserAgent(), 120), c.clientIP(r))
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
