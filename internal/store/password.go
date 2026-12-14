package store

import (
	"sync"

	"github.com/menkar-dev/doska/internal/issue"
	"golang.org/x/crypto/bcrypt"
)

// Пароль хранится только bcrypt-хэшем. Хэширует и сравнивает этот файл; репозитории пользователей хэш не читают
// и не считают.

// bcryptCost поднимать можно, снижается только в тестах.
var bcryptCost = 11

// Hasher — bcrypt над портом issue.PasswordHasher.
func (s *Store) Hasher() issue.PasswordHasher { return bcryptHasher{} }

type bcryptHasher struct{}

var (
	// dummyHash выравнивает время ответа «нет такого пользователя» и «пароль не тот»; считается при первом
	// входе, а не при каждом запуске процесса.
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
