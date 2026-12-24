package issue

import "context"

// TokenRepo — порт хранения личных токенов и учёта общего токена: строки, без правил. Хэш отдаёт только
// TokenByPrefix — для проверки в TokenUser.
type TokenRepo interface {
	TokenByPrefix(ctx context.Context, prefix string) (t *APIToken, hash string, found bool, err error)
	TokenByID(ctx context.Context, id int64) (t *APIToken, found bool, err error)
	// Tokens — токены пользователя, новые первыми, отозванные тоже.
	Tokens(ctx context.Context, userID int64) ([]*APIToken, error)
	LegacyUsage(ctx context.Context) ([]*LegacyUse, error)
}

// TokenTx — запись токенов над единицей работы.
type TokenTx interface {
	TokenRepo
	InsertToken(ctx context.Context, t APIToken, hash string) (int64, error)
	RevokeToken(ctx context.Context, id int64, at string) error
	// RevokeUserTokens отзывает все живые токены пользователя и говорит, сколько их было.
	RevokeUserTokens(ctx context.Context, userID int64, at string) (int64, error)
	TouchToken(ctx context.Context, id int64, at string) error
	// AddLegacyUsage прибавляет n запросов автору общего токена; last — время последнего.
	AddLegacyUsage(ctx context.Context, author string, n int64, first, last string) error
	// PruneLegacyUsage убирает авторов без записей с before.
	PruneLegacyUsage(ctx context.Context, before string) error
}
