package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/issue"
)

// NewTask — вход создания; правила и сценарий живут в internal/issue.
type NewTask = issue.NewTask

// issueTx — единица работы доменов, у которых ещё нет своего репозитория: связи, комментарии, вложения. Задач она
// не пишет (это taskTx), здесь события журнала, штамп времени и чтения связей. q — запросчик чтений: транзакция,
// а вне единицы (tx пуст) — база.
type issueTx struct {
	s  *Store
	tx *sql.Tx
	q  Querier
	// Правила записи в проект, выбора версии, спринта, задачи и меток — в internal/issue; здесь они гоняются
	// над репозиториями этой же единицы работы.
	issue.Rules
}

func newIssueTx(s *Store, tx *sql.Tx) issueTx {
	u := newTaskUnit(s, tx)
	return issueTx{s: s, tx: tx, q: u.q, Rules: issue.UnitRules(u)}
}

// Emit пишет побочные эффекты сценария: обработчики — в internal/issue, записи — здесь.
func (t issueTx) Emit(ctx context.Context, e issue.Event) error {
	return t.s.effects(t.tx).Emit(ctx, e)
}

func (t issueTx) Stamp() string { return t.s.Stamp() }

func (t issueTx) Touch(ctx context.Context, id int64) error {
	return t.s.taskTx(t.q, t.tx).Touch(ctx, id)
}

func (t issueTx) TaskLabel(ctx context.Context, id int64) string {
	return t.s.taskTx(t.q, t.tx).TaskLabel(ctx, id)
}

func (t issueTx) ParentOf(ctx context.Context, id int64) (int64, error) {
	return t.s.taskTx(t.q, t.tx).ParentOf(ctx, id)
}
