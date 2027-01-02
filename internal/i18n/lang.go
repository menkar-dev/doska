package i18n

import (
	"context"
)

// for nested events without a catalogue template
var joinSeps = map[string]string{EvJoinKey: ", ", EvJoinSemi: "; "}

const (
	EvJoinKey  = "ev.join"
	EvJoinSemi = "ev.join_semi"
)

type langKey struct{}

func WithLang(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, langKey{}, lang)
}

func LangOfCtx(ctx context.Context) string {
	if l, ok := ctx.Value(langKey{}).(string); ok && ValidLang(l) {
		return l
	}
	return DefaultLng
}
