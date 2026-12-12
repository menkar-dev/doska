package issue

import (
	"math"
	"strings"
)

// Owner — имя владельца в данных и журнале.
const Owner = "владелец"

// NormAssignee сводит «owner», «me» и «владелец» к одному имени.
func NormAssignee(a string) string {
	a = strings.TrimSpace(a)
	switch strings.ToLower(a) {
	case "owner", "владелец", "me":
		return Owner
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
	if strings.EqualFold(a, "owner") {
		return Owner
	}
	return a
}
