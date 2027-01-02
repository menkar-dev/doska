package store

import (
	"sync"

	"github.com/menkar-dev/doska/internal/issue"
	"golang.org/x/crypto/bcrypt"
)

// lowered in tests only
var bcryptCost = 11

func (s *Store) Hasher() issue.PasswordHasher { return bcryptHasher{} }

type bcryptHasher struct{}

var (
	// Evens out the response time of "no such user" and "wrong password".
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
