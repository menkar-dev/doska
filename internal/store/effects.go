package store

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// effectPorts — записи журнала и чтения блокеров для обработчиков эффектов (issue.Effects): какие записи
// писать и кого уведомлять, решает internal/issue, здесь они только ложатся в базу той же транзакцией.
type effectPorts struct {
	s  *Store
	tx *sql.Tx
}

// effects — обработчики эффектов над транзакцией tx.
func (s *Store) effects(tx *sql.Tx) *issue.Effects { return issue.NewEffects(effectPorts{s, tx}) }

func (p effectPorts) AppendEvent(ctx context.Context, task int64, author string, e i18n.M) (int64, error) {
	return p.s.entryTx(p.tx).AppendEvent(ctx, task, author, e)
}

func (p effectPorts) AppendComment(ctx context.Context, task int64, author, text string) (int64, error) {
	return p.s.entryTx(p.tx).AppendComment(ctx, task, author, text)
}

func (p effectPorts) NotifyMention(ctx context.Context, who string, task, entry int64) error {
	return p.s.notificationTx(p.tx).Mention(ctx, who, task, entry)
}

func (p effectPorts) NotifyWatch(ctx context.Context, who string, task, entry int64) error {
	return p.s.notificationTx(p.tx).Watch(ctx, who, task, entry)
}

func (p effectPorts) TouchTask(ctx context.Context, task int64) error {
	return p.s.taskTx(p.tx, p.tx).Touch(ctx, task)
}

func (p effectPorts) OpenBlockers(ctx context.Context, task int64) ([]int64, error) {
	return openBlockersTx(ctx, p.tx, task)
}

func (p effectPorts) BlockerFacts(ctx context.Context, blocker int64) issue.BlockerFacts {
	return blockerFacts{p.tx, blocker}
}

// blockerFacts — названия блокера для событий зависимых; читаются, когда понадобились.
type blockerFacts struct {
	q  Querier
	id int64
}

func (f blockerFacts) Name(ctx context.Context) string { return blockerName(ctx, f.q, f.id) }

func (f blockerFacts) Label(ctx context.Context) string { return taskLabel(ctx, f.q, f.id) }

func (f blockerFacts) Labels(ctx context.Context, ids []int64) string {
	return labelList(ctx, f.q, ids)
}

// blockerName — «KEY Название» (без ключа — «#номер Название») для событий.
func blockerName(ctx context.Context, q Querier, id int64) string {
	key, title, ok := TaskInfo(ctx, q, id)
	if !ok {
		return "#" + strconv.FormatInt(id, 10)
	}
	if key == "" {
		key = "#" + strconv.FormatInt(id, 10)
	}
	return key + " " + ShortTitle(title)
}
