package service

import "github.com/menkar-dev/doska/internal/issue"

// TokenDTO — личный токен наружу: без секрета и хэша, только префикс для узнавания.
type TokenDTO struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	RevokedAt  string `json:"revoked_at,omitempty"`
}

// IssuedTokenDTO — ответ на выдачу: токен целиком, один раз.
type IssuedTokenDTO struct {
	TokenDTO
	Token string `json:"token"`
	// NewAgent — агент заведён этой выдачей (-token-for), ролей у него ещё нет.
	NewAgent bool `json:"-"`
}

// TokenInputDTO — вход выдачи токена.
type TokenInputDTO struct {
	Name      string
	ExpiresAt string
}

// LegacyUseDTO — запросы по общему токену под одним автором.
type LegacyUseDTO struct {
	Author    string `json:"author"`
	Requests  int64  `json:"requests"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
}

func tokenDTO(t *issue.APIToken) TokenDTO {
	return TokenDTO{ID: t.ID, UserID: t.UserID, Name: t.Name, Prefix: t.Prefix, CreatedAt: t.CreatedAt,
		LastUsedAt: t.LastUsedAt, ExpiresAt: t.ExpiresAt, RevokedAt: t.RevokedAt}
}

func tokenDTOs(ts []*issue.APIToken) []*TokenDTO {
	out := make([]*TokenDTO, 0, len(ts))
	for _, t := range ts {
		d := tokenDTO(t)
		out = append(out, &d)
	}
	return out
}

func issuedTokenDTO(t *issue.IssuedToken) *IssuedTokenDTO {
	if t == nil {
		return nil
	}
	return &IssuedTokenDTO{TokenDTO: tokenDTO(t.Token), Token: t.Secret}
}
