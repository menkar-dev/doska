package issue

import (
	"math"
	"strings"
	"sync/atomic"
)

// Дальше подпись читают из строки kind = owner, сам литерал нигде не сравнивается.
const DefaultOwnerAuthor = "владелец"

var ownerAuthor atomic.Pointer[string]

// До SetOwner — подпись первого посева.
func Owner() string {
	if p := ownerAuthor.Load(); p != nil {
		return *p
	}
	return DefaultOwnerAuthor
}

// Пишет только при смене: параллельные открытия хранилищ в тестах не гоняются за значением.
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

// пусто — «api», «owner» — подпись DefaultOwnerAuthor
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
