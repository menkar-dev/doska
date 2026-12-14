package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// AuditRepo — порт чтения журнала настроек: запросы и сборка модели, без правил.
type AuditRepo interface {
	// AuditEntries — до limit записей по id: после after (0 — с начала), по возрастанию при asc.
	AuditEntries(ctx context.Context, after int64, asc bool, limit int) ([]AuditEntry, error)
	// AuditCount — число всех записей.
	AuditCount(ctx context.Context) (int, error)
}

// AuditTx — запись журнала настроек в транзакции единицы работы; метод Audit с той же сигнатурой есть у AdminTx, SprintUnit и UserUnit.
type AuditTx interface {
	// Audit пишет событие: адресат и ключ с аргументами.
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}
