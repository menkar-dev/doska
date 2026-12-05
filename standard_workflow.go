package main

// Процесс «Standard» по умолчанию (DOSKA-144): как он работает на живой доске — девять статусов
// с флагами и WIP и 35 переходов. Одно описание (standard_workflow.json) для обоих бэкендов:
// миграция SQLite №26 и шаг №4 миграций Postgres зовут одну и ту же applyStandardWorkflow.
// Начальные посевы (SQLite №3 + №25, schema_pg.sql) дают шесть статусов без переходов;
// этот шаг достраивает их до целевой формы — но только если процесс №1 всё ещё нетронутый посев.

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

//go:embed standard_workflow.json
var standardWorkflowJSON []byte

type stdStatus struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Color      string `json:"color"`
	Category   string `json:"category"`
	WIP        int    `json:"wip"`
	Pos        int    `json:"pos"`
	Queue      bool   `json:"queue"`
	WaitsOwner bool   `json:"waits_owner"`
}

// stdWorkflow — разобранный standard_workflow.json. Untouched — отпечаток начального посева
// (то, что считается «нетронутым»), Statuses — целевой порядок статусов (позиция = индекс),
// Transitions — разрешённые переходы по статусам-источникам.
type stdWorkflow struct {
	Name        string              `json:"name"`
	Untouched   []stdStatus         `json:"untouched"`
	Statuses    []stdStatus         `json:"statuses"`
	Transitions map[string][]string `json:"transitions"`
}

func loadStandardWorkflow() (stdWorkflow, error) {
	var w stdWorkflow
	if err := json.Unmarshal(standardWorkflowJSON, &w); err != nil {
		return w, fmt.Errorf("standard_workflow.json: %w", err)
	}
	for i := range w.Statuses {
		w.Statuses[i].Pos = i
	}
	return w, nil
}

// stdTx — то, что нужно шагу от транзакции: SQLite даёт *sql.Tx, Postgres — pgx.Tx (см. pgstore.go).
// Запросы пишутся с ?; бэкенд сам переводит их в свой стиль.
type stdTx interface {
	exec(q string, args ...any) error
	// column — первый столбец всех строк запроса, текстом.
	column(q string, args ...any) ([]string, error)
}

// stdDialect — расхождения двух баз внутри шага.
type stdDialect struct {
	boolean bool   // Postgres: флаги — boolean, SQLite: 0/1
	nowExpr string // выражение «сейчас» в формате колонки audit.at
}

func (d stdDialect) flag(b bool) any {
	if d.boolean {
		return b
	}
	if b {
		return 1
	}
	return 0
}

// stdFingerprint — отпечаток статуса: все колонки, по которым посев сравнивается с правкой руками.
func stdFingerprint(s stdStatus) string {
	wo, q := 0, 0
	if s.WaitsOwner {
		wo = 1
	}
	if s.Queue {
		q = 1
	}
	return fmt.Sprintf("%s|%s|%s|%s|%d|%d|%d|%d", s.Key, s.Label, s.Color, s.Category, s.WIP, s.Pos, wo, q)
}

// standardWorkflowUntouched — процесс №1 всё ещё начальный посев: называется Standard, статусы
// совпадают с посевом до последнего поля, переходов нет. Переименованный статус, лишний или
// удалённый статус, подправленный цвет/WIP/флаг, хоть один переход — процесс правили, и шаг
// его не трогает (на живой доске так и есть: она уже в целевой форме, а её статусы и переходы —
// чужая работа). Нет процесса №1 — тоже «не нетронутый».
func standardWorkflowUntouched(tx stdTx, w stdWorkflow) (bool, error) {
	names, err := tx.column(`SELECT name FROM workflows WHERE id = 1`)
	if err != nil || len(names) != 1 || names[0] != w.Name {
		return false, err
	}
	n, err := tx.column(`SELECT CAST(count(*) AS TEXT) FROM workflow_transitions WHERE workflow_id = 1`)
	if err != nil || len(n) != 1 || n[0] != "0" {
		return false, err
	}
	got, err := tx.column(`SELECT key || '|' || label || '|' || color || '|' || category || '|' || CAST(COALESCE(wip, 0) AS TEXT)
		|| '|' || CAST(pos AS TEXT) || '|' || CAST(CAST(waits_owner AS INTEGER) AS TEXT) || '|' || CAST(CAST(queue AS INTEGER) AS TEXT)
		FROM workflow_statuses WHERE workflow_id = 1`)
	if err != nil {
		return false, err
	}
	want := make([]string, 0, len(w.Untouched))
	for _, s := range w.Untouched {
		want = append(want, stdFingerprint(s))
	}
	sort.Strings(got)
	sort.Strings(want)
	return strings.Join(got, "\n") == strings.Join(want, "\n"), nil
}

// applyStandardWorkflow приводит нетронутый «Standard» (workflow №1) к целевой форме. Идемпотентна:
// после неё отпечаток уже не совпадает с посевом, повторный прогон ничего не делает. Задачи не
// трогаются — каждый старый ключ статуса есть и в новой форме. В журнал настроек пишется запись.
func applyStandardWorkflow(tx stdTx, d stdDialect) error {
	w, err := loadStandardWorkflow()
	if err != nil {
		return err
	}
	ok, err := standardWorkflowUntouched(tx, w)
	if err != nil || !ok {
		return err
	}
	for _, s := range w.Statuses {
		var wip any
		if s.WIP > 0 {
			wip = s.WIP
		}
		// Ключ уже в посеве — правим по месту (пустая выборка у новых), иначе вставляем.
		if err := tx.exec(`UPDATE workflow_statuses SET label = ?, color = ?, category = ?, wip = ?, pos = ?, waits_owner = ?, queue = ?
			WHERE workflow_id = 1 AND key = ?`,
			s.Label, s.Color, s.Category, wip, s.Pos, d.flag(s.WaitsOwner), d.flag(s.Queue), s.Key); err != nil {
			return err
		}
		if err := tx.exec(`INSERT INTO workflow_statuses (workflow_id, key, label, color, category, wip, pos, waits_owner, queue)
			VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			s.Key, s.Label, s.Color, s.Category, wip, s.Pos, d.flag(s.WaitsOwner), d.flag(s.Queue)); err != nil {
			return err
		}
	}
	// Порядок переходов не важен, но для воспроизводимости — по порядку статусов.
	for _, s := range w.Statuses {
		for _, to := range w.Transitions[s.Key] {
			if err := tx.exec(`INSERT INTO workflow_transitions (workflow_id, from_key, to_key) VALUES (1, ?, ?)`, s.Key, to); err != nil {
				return err
			}
		}
	}
	return tx.exec(`INSERT INTO audit (at, author, subject, text) VALUES (` + d.nowExpr + `, 'миграция', 'workflow:1',
		'Процесс «Standard» доведён до формы живой доски: 9 статусов с флагами и WIP, 35 переходов (DOSKA-144)')`)
}

// verifyStandardWorkflow сверяет процесс №1 с описанием; ошибка называет первое расхождение. Для тестов.
func verifyStandardWorkflow(tx stdTx) error {
	w, err := loadStandardWorkflow()
	if err != nil {
		return err
	}
	got, err := tx.column(`SELECT key || '|' || label || '|' || color || '|' || category || '|' || CAST(COALESCE(wip, 0) AS TEXT)
		|| '|' || CAST(pos AS TEXT) || '|' || CAST(CAST(waits_owner AS INTEGER) AS TEXT) || '|' || CAST(CAST(queue AS INTEGER) AS TEXT)
		FROM workflow_statuses WHERE workflow_id = 1`)
	if err != nil {
		return err
	}
	var want []string
	for _, s := range w.Statuses {
		want = append(want, stdFingerprint(s))
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		return fmt.Errorf("statuses:\n got %q\nwant %q", got, want)
	}
	gt, err := tx.column(`SELECT from_key || '>' || to_key FROM workflow_transitions WHERE workflow_id = 1`)
	if err != nil {
		return err
	}
	var wt []string
	for from, tos := range w.Transitions {
		for _, to := range tos {
			wt = append(wt, from+">"+to)
		}
	}
	sort.Strings(gt)
	sort.Strings(wt)
	if strings.Join(gt, "\n") != strings.Join(wt, "\n") {
		return fmt.Errorf("transitions: got %d, want %d", len(gt), len(wt))
	}
	return nil
}

// sqlStdTx — stdTx поверх *sql.Tx (SQLite).
type sqlStdTx struct{ tx *sql.Tx }

func (t sqlStdTx) exec(q string, args ...any) error {
	_, err := t.tx.Exec(q, args...)
	return err
}

func (t sqlStdTx) column(q string, args ...any) ([]string, error) {
	rows, err := t.tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// standardWorkflowSQLite — миграция №26: данные, схемы не трогает.
func standardWorkflowSQLite(tx *sql.Tx) error {
	return applyStandardWorkflow(sqlStdTx{tx}, stdDialect{nowExpr: `strftime('%Y-%m-%dT%H:%M:%fZ', 'now')`})
}

// pgStdTx — stdTx поверх pgx.Tx (Postgres).
type pgStdTx struct {
	ctx context.Context
	tx  pgx.Tx
}

func (t pgStdTx) exec(q string, args ...any) error {
	_, err := t.tx.Exec(t.ctx, rebind(q), args...)
	return err
}

func (t pgStdTx) column(q string, args ...any) ([]string, error) {
	rows, err := t.tx.Query(t.ctx, rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// standardWorkflowPG — шаг №4 миграций Postgres. Счётчик cumulative flow там ведёт код слоя
// хранилища, а не триггеры, так что сдвигаем его здесь: статусы процесса изменились.
func standardWorkflowPG(ctx context.Context, tx pgx.Tx) error {
	t := pgStdTx{ctx, tx}
	if err := applyStandardWorkflow(t, stdDialect{boolean: true, nowExpr: `now()`}); err != nil {
		return err
	}
	return t.exec(`UPDATE flow_rev SET n = n + 1`)
}
