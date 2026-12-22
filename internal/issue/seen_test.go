package issue

import (
	"errors"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

func TestCheckSeen(t *testing.T) {
	now := map[string]string{"name": "Имя", "goal": "строка\r\nвторая", "end_date": ""}
	for _, c := range []struct {
		name string
		seen map[string]string
		want error
	}{
		{"без проверки", nil, nil},
		{"то же", map[string]string{"name": "Имя", "end_date": ""}, nil},
		{"перевод строки из браузера", map[string]string{"goal": "строка\nвторая"}, nil},
		{"поле изменили", map[string]string{"name": "Прежнее"}, i18n.ErrConflict},
		{"неизвестное поле", map[string]string{"nome": "Имя"}, i18n.ErrInvalid},
	} {
		if err := CheckSeen(c.seen, now); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, ждали %v", c.name, err, c.want)
		}
	}
}
