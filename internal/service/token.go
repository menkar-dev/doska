package service

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// TokenService — личные API-токены (выдача, список, отзыв, проверка) и учёт запросов по общему токену.
// Правила — internal/issue/token.go; секрет живёт только в ответе на выдачу.
type TokenService struct {
	users  issue.UserRepo
	tokens issue.TokenRepo
	units  issue.UserUnits
	now    func() time.Time

	mu     sync.Mutex
	legacy map[string]*issue.LegacyUse // ещё не записанные в базу запросы по общему токену
}

func NewTokenService(users issue.UserRepo, tokens issue.TokenRepo, units issue.UserUnits) *TokenService {
	return &TokenService{users: users, tokens: tokens, units: units, now: time.Now, legacy: map[string]*issue.LegacyUse{}}
}

func (s *Service) Tokens() *TokenService { return s.tokens }

// selfOrAdmin — токенами пользователя распоряжается он сам или администратор.
func selfOrAdmin(ctx context.Context, userID int64) error {
	if p := PrincipalOf(ctx); p != nil && p.UserID == userID {
		return nil
	}
	return RequireAdmin(ctx)
}

// Issue выдаёт токен; ответ — единственное место, где виден секрет.
func (s *TokenService) Issue(ctx context.Context, userID int64, in TokenInputDTO) (*IssuedTokenDTO, error) {
	if err := selfOrAdmin(ctx, userID); err != nil {
		return nil, err
	}
	t, err := issue.IssueToken(ctx, s.units, s.users, userID, in.Name, in.ExpiresAt, s.now())
	return issuedTokenDTO(t), err
}

// IssueFor — выдача при запуске (doska -token-for): права не проверяет, нового агента заводит без ролей, как интерфейс.
func (s *TokenService) IssueFor(ctx context.Context, author, name string) (*IssuedTokenDTO, error) {
	u, created, err := s.userFor(ctx, author)
	if err != nil {
		return nil, err
	}
	t, err := issue.IssueToken(ctx, s.units, s.users, u.ID, name, "", s.now())
	if err != nil {
		return nil, err
	}
	out := issuedTokenDTO(t)
	out.NewAgent = created
	return out, nil
}

// userFor — пользователь с этим логином или именем подписи; нет — новый агент (created).
func (s *TokenService) userFor(ctx context.Context, author string) (u *issue.User, created bool, err error) {
	author = strings.TrimSpace(author)
	if issue.NormAssignee(author) == issue.Owner() {
		u, err = issue.LoadOwner(ctx, s.users)
		return u, false, err
	}
	u, found, err := s.users.UserByName(ctx, issue.NormUsername(author))
	if err == nil && !found {
		u, found, err = s.users.UserByAuthor(ctx, author)
	}
	if err != nil || found {
		return u, false, err
	}
	id, err := issue.CreateAgent(ctx, s.units, author, "")
	if err != nil {
		return nil, false, err
	}
	u, err = issue.LoadUser(ctx, s.users, id)
	return u, true, err
}

func (s *TokenService) List(ctx context.Context, userID int64) ([]*TokenDTO, error) {
	if err := selfOrAdmin(ctx, userID); err != nil {
		return nil, err
	}
	if _, err := issue.LoadUser(ctx, s.users, userID); err != nil {
		return nil, err
	}
	ts, err := s.tokens.Tokens(ctx, userID)
	return tokenDTOs(ts), err
}

func (s *TokenService) Revoke(ctx context.Context, userID, tokenID int64) error {
	if err := selfOrAdmin(ctx, userID); err != nil {
		return err
	}
	return issue.RevokeToken(ctx, s.units, userID, tokenID, s.now())
}

// Authenticate — пользователь живого личного токена; ok == false — токен не годится (любая причина).
func (s *TokenService) Authenticate(ctx context.Context, raw string) (*UserDTO, bool) {
	u, ok := issue.TokenUser(ctx, s.units, s.tokens, s.users, raw, s.now())
	return userDTO(u), ok
}

// Пределы учёта общего токена: ключей в памяти до сброса и срок строки в базе без запросов.
const (
	legacyMaxKeys = 1000
	legacyOther   = "(other)"
	LegacyKeep    = 90 * 24 * time.Hour
	// LegacyAll — строка учёта «все запросы, и чтения» режима warn; остальные строки — только записи.
	LegacyAll = "(all requests)"
)

// CountLegacy — ещё одна запись по общему токену под этим автором. Ключей в памяти не больше legacyMaxKeys:
// сверх них — общий «(other)».
func (s *TokenService) CountLegacy(author string) {
	if r := []rune(author); len(r) > 200 {
		author = string(r[:200])
	}
	at := s.now().UTC().Format(issue.TimeLayout)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.legacy[author]; !ok && len(s.legacy) >= legacyMaxKeys {
		author = legacyOther
	}
	u := s.legacy[author]
	if u == nil {
		u = &issue.LegacyUse{Author: author, FirstSeen: at}
		s.legacy[author] = u
	}
	u.Requests++
	u.LastSeen = at
}

// FlushLegacy пишет накопленный учёт в базу; не записанное возвращается в счётчик.
func (s *TokenService) FlushLegacy(ctx context.Context) error {
	s.mu.Lock()
	batch := s.legacy
	s.legacy = map[string]*issue.LegacyUse{}
	s.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	before := s.now().Add(-LegacyKeep).UTC().Format(issue.TimeLayout)
	err := s.units.Write(ctx, func(w issue.UserUnit) error {
		for _, u := range batch {
			if err := w.TokenTx().AddLegacyUsage(ctx, u.Author, u.Requests, u.FirstSeen, u.LastSeen); err != nil {
				return err
			}
		}
		return w.TokenTx().PruneLegacyUsage(ctx, before)
	})
	if err != nil {
		s.mu.Lock()
		for k, u := range batch {
			if cur := s.legacy[k]; cur != nil {
				cur.Requests += u.Requests
				cur.FirstSeen = u.FirstSeen
			} else {
				s.legacy[k] = u
			}
		}
		s.mu.Unlock()
	}
	return err
}

// LoopLegacy сбрасывает учёт в базу раз в every и при остановке.
func (s *TokenService) LoopLegacy(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := s.FlushLegacy(context.WithoutCancel(ctx)); err != nil {
				log.Printf("учёт общего токена: %v", err)
			}
			return
		case <-t.C:
			if err := s.FlushLegacy(ctx); err != nil {
				log.Printf("учёт общего токена: %v", err)
			}
		}
	}
}

// LegacyUsage — кто ещё пишет с общим токеном: по автору, с последней записью. Право (админ в интерфейсе)
// проверяет адаптер; здесь — RequireAdmin, как у прочих настроек.
func (s *TokenService) LegacyUsage(ctx context.Context) ([]*LegacyUseDTO, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := s.FlushLegacy(ctx); err != nil {
		return nil, err
	}
	us, err := s.tokens.LegacyUsage(ctx)
	out := make([]*LegacyUseDTO, 0, len(us))
	for _, u := range us {
		out = append(out, &LegacyUseDTO{Author: u.Author, Requests: u.Requests, FirstSeen: u.FirstSeen, LastSeen: u.LastSeen})
	}
	return out, err
}

// LooksLikePersonalToken — строка в форме личного токена.
func LooksLikePersonalToken(v string) bool { return issue.LooksLikePersonalToken(v) }
