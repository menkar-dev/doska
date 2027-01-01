package issue

import (
	"math"
	"strings"
	"sync/atomic"
)

// From then on the signature is read from the row with kind = owner.
const DefaultOwnerAuthor = OwnerUser

// The default signature of older boards; their data and exports hold it, and nobody else gets it.
const LegacyOwnerAuthor = "владелец"

func ReservedSignature(a string) bool {
	return NormAssignee(a) == Owner() || strings.EqualFold(strings.TrimSpace(a), LegacyOwnerAuthor)
}

var ownerAuthor atomic.Pointer[string]

// The first seed signature until SetOwner is called.
func Owner() string {
	if p := ownerAuthor.Load(); p != nil {
		return *p
	}
	return DefaultOwnerAuthor
}

// Writes only on change, so stores opened in parallel by tests do not race.
func SetOwner(author string) {
	if author != "" && author != Owner() {
		ownerAuthor.Store(&author)
	}
}

func NormAssignee(a string) string {
	a = strings.TrimSpace(a)
	if l := strings.ToLower(a); l == OwnerUser || l == "me" || strings.EqualFold(a, Owner()) {
		return Owner()
	}
	return a
}

func HoursToMin(h float64) int { return int(math.Round(h * 60)) }

func MinToHours(m int) float64 { return math.Round(float64(m)/60*100) / 100 }

// "" means "api", "owner" means the signature of the owner of this board
func AuthorOr(a string) string {
	a = strings.TrimSpace(a)
	if a == "" {
		return "api"
	}
	if strings.EqualFold(a, OwnerUser) {
		return Owner()
	}
	return a
}
