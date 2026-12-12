package i18n

import (
	"context"
)

// joinSeps — ключи, склеивающие вложенные события без шаблона в каталоге.
var joinSeps = map[string]string{EvJoinKey: ", ", EvJoinSemi: "; "}

const (
	EvJoinKey  = "ev.join"
	EvJoinSemi = "ev.join_semi"
)

type langKey struct{}

// WithLang — язык, на котором читатель получит записи журнала.
func WithLang(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, langKey{}, lang)
}

func LangOfCtx(ctx context.Context) string {
	if l, ok := ctx.Value(langKey{}).(string); ok && ValidLang(l) {
		return l
	}
	return DefaultLng
}
