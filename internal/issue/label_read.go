package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила чтения меток: отказ «нет такой».

// LoadLabel — метка по ключу; нет такой — NotFound.
func LoadLabel(ctx context.Context, r LabelRepo, key string) (*Label, error) {
	l, found, err := r.Label(ctx, key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.label", key)
	}
	return l, nil
}
