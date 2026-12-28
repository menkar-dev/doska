package store

import (
	"sync"

	"github.com/menkar-dev/doska/internal/issue"
	"golang.org/x/crypto/bcrypt"
)

// Репозитории пользователей хэш не читают и не считают.

// Снижается только в тестах.
var bcryptCost = 11

func (s *Store) Hasher() issue.PasswordHasher { return bcryptHasher{} }

type bcryptHasher struct{}

var (
	// Выравнивает время ответа «нет такого пользователя» и «пароль не тот».
	dummyOnce sync.Once
	dummyHash []byte
)

func (bcryptHasher) Hash(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	return string(h), err
}

func (bcryptHasher) Verify(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

func (bcryptHasher) Burn(pw string) {
	dummyOnce.Do(func() { dummyHash, _ = bcrypt.GenerateFromPassword([]byte("doska-no-such-user"), bcryptCost) })
	bcrypt.CompareHashAndPassword(dummyHash, []byte(pw))
}
