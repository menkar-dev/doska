package issue

import (
	"math"
	"strings"
	"sync/atomic"
)

// DefaultOwnerAuthor — подпись владельца в данных при первом посеве справочника; дальше её читают из строки
// kind = owner (Owner), сам литерал нигде не сравнивается.
const DefaultOwnerAuthor = "владелец"

var ownerAuthor atomic.Pointer[string]

// Owner — имя подписи владельца в данных и журнале: author строки справочника kind = owner. Его ставит
// хранилище при открытии (SetOwner); до этого — подпись первого посева.
func Owner() string {
	if p := ownerAuthor.Load(); p != nil {
		return *p
	}
	return DefaultOwnerAuthor
}

// SetOwner запоминает подпись владельца из справочника. Пишет только при смене: параллельные открытия хранилищ
// в тестах не гоняются за одним значением.
func SetOwner(author string) {
	if author != "" && author != Owner() {
		ownerAuthor.Store(&author)
	}
}

// NormAssignee сводит «owner», «me» и подпись владельца к подписи владельца.
func NormAssignee(a string) string {
	a = strings.TrimSpace(a)
	if l := strings.ToLower(a); l == OwnerUser || l == "me" || strings.EqualFold(a, Owner()) {
		return Owner()
	}
	return a
}

// HoursToMin — часы в целые минуты.
func HoursToMin(h float64) int { return int(math.Round(h * 60)) }

// MinToHours — минуты в часы с точностью до сотой.
func MinToHours(m int) float64 { return math.Round(float64(m)/60*100) / 100 }

// AuthorOr — подпись записи: пустая — «api», «owner» — владелец.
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
