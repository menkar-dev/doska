package issue

import "context"

// Хэш отдаёт только TokenByPrefix.
type TokenRepo interface {
	TokenByPrefix(ctx context.Context, prefix string) (t *APIToken, hash string, found bool, err error)
	TokenByID(ctx context.Context, id int64) (t *APIToken, found bool, err error)
	Tokens(ctx context.Context, userID int64) ([]*APIToken, error)
	LegacyUsage(ctx context.Context) ([]*LegacyUse, error)
}

type TokenTx interface {
	TokenRepo
	InsertToken(ctx context.Context, t APIToken, hash string) (int64, error)
	RevokeToken(ctx context.Context, id int64, at string) error
	// Возвращает число отозванных.
	RevokeUserTokens(ctx context.Context, userID int64, at string) (int64, error)
	TouchToken(ctx context.Context, id int64, at string) error
	AddLegacyUsage(ctx context.Context, author string, n int64, first, last string) error
	// Авторы без записей с before.
	PruneLegacyUsage(ctx context.Context, before string) error
}
