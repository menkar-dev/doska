package issue

import (
	"math"
	"strings"
	"sync/atomic"
)

// Дальше подпись читают из строки kind = owner.
const DefaultOwnerAuthor = OwnerUser

// Подпись по умолчанию у ранее заведённых досок: она есть в их данных и выгрузках, никому другому не достаётся.
const LegacyOwnerAuthor = "владелец"

// ReservedSignature reports whether no agent or person may take the name.
func ReservedSignature(a string) bool {
	return NormAssignee(a) == Owner() || strings.EqualFold(strings.TrimSpace(a), LegacyOwnerAuthor)
}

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

// пусто — «api», «owner» — подпись owner этой доски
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
