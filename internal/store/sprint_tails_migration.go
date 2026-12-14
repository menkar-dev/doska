package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Данные для закрытых спринтов, завершённых до заморозки состава целиком: хвост, уехавший при
// закрытии, в sprint_tasks не попал. Он восстанавливается из событий переноса в журнале задач
// (по ключу события и по прежнему русскому тексту), SP на момент закрытия — «было» из первого
// изменения оценки после переноса, нет такого — текущие. Добавляются только недостающие строки,
// повторный запуск ничего не меняет. Схема не трогается: шаг ходит под ролью с DML.

// migRunner — запросы миграции с ? для SQLite и Postgres; строки — []any из драйвера.
type migRunner interface {
	rows(q string, args ...any) ([][]any, error)
	exec(q string, args ...any) error
}

type sqlRunner struct {
	ctx context.Context
	tx  *sql.Tx
}

func (r sqlRunner) rows(q string, args ...any) ([][]any, error) {
	rs, err := r.tx.QueryContext(r.ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	cols, _ := rs.Columns()
	var out [][]any
	for rs.Next() {
		row := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range row {
			ptr[i] = &row[i]
		}
		if err := rs.Scan(ptr...); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rs.Err()
}

func (r sqlRunner) exec(q string, args ...any) error {
	_, err := r.tx.ExecContext(r.ctx, q, args...)
	return err
}

type pgxRunner struct {
	ctx context.Context
	tx  pgx.Tx
}

func (r pgxRunner) rows(q string, args ...any) ([][]any, error) {
	rs, err := r.tx.Query(r.ctx, rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out [][]any
	for rs.Next() {
		v, err := rs.Values()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rs.Err()
}

func (r pgxRunner) exec(q string, args ...any) error {
	_, err := r.tx.Exec(r.ctx, rebind(q), args...)
	return err
}

func migInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int32:
		return int64(x)
	case int:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}

func migStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	return ""
}

var (
	reLegacyTail = regexp.MustCompile(`^Спринт: .* → .* \(завершён «(.+?)»\)`)
	reLegacySP   = regexp.MustCompile(`Оценка, SP: (\d+|—) →`)
)

// tailSprintName — имя спринта из события завершения, в котором задача уехала дальше; иначе пусто.
// Событие лежит либо само (ev.chg), либо частью склейки со сменой статуса (ev.join); записи до
// ключей — русским текстом.
func tailSprintName(key, argsJSON, text string) string {
	if argsJSON == "" || key == "" {
		if m := reLegacyTail.FindStringSubmatch(text); m != nil {
			return m[1]
		}
		return ""
	}
	var args []any
	if json.Unmarshal([]byte(argsJSON), &args) != nil {
		return ""
	}
	chg := func(a []any) string {
		if len(a) < 4 {
			return ""
		}
		f, _ := a[0].(map[string]any)
		name, _ := a[1].(string)
		why, _ := json.Marshal(a[3])
		if f["$"] == "f" && f["v"] == "Sprint" && strings.Contains(string(why), `"ev.why_sprint_done"`) {
			return name
		}
		return ""
	}
	return eachChg(key, args, chg)
}

// eachChg вызывает f на аргументах события ev.chg — самого или вложенного в склейку.
func eachChg(key string, args []any, f func([]any) string) string {
	if key == "ev.chg" {
		return f(args)
	}
	for _, p := range args {
		if m, _ := p.(map[string]any); m != nil && m["k"] == "ev.chg" {
			if a, _ := m["a"].([]any); a != nil {
				if n := f(a); n != "" {
					return n
				}
			}
		}
	}
	return ""
}

// estimateFrom — прежняя оценка из события изменения оценки: (значение, найдено). «—» — без оценки.
func estimateFrom(key, argsJSON, text string) (*int, bool) {
	parse := func(s string) *int {
		if n, err := strconv.Atoi(s); err == nil {
			return &n
		}
		return nil
	}
	if argsJSON == "" || key == "" {
		if m := reLegacySP.FindStringSubmatch(text); m != nil {
			return parse(m[1]), true
		}
		return nil, false
	}
	var args []any
	if json.Unmarshal([]byte(argsJSON), &args) != nil {
		return nil, false
	}
	var out *int
	found := false
	eachChg(key, args, func(a []any) string {
		if len(a) < 3 {
			return ""
		}
		if f, _ := a[0].(map[string]any); f["$"] == "f" && f["v"] == "Estimation" {
			switch v := a[1].(type) {
			case string:
				out = parse(v)
			case float64:
				n := int(v)
				out = &n
			}
			found = true
			return "x"
		}
		return ""
	})
	return out, found
}

// restoreClosedTails дописывает закрытым спринтам недостающий хвост; возвращает число добавленных
// строк. Расхождение с scope_points и невосстановимые (удалённые) задачи — в лог.
func restoreClosedTails(db migRunner) (int, error) {
	sps, err := db.rows(`SELECT id, name, COALESCE(scope_points, -1) FROM sprints WHERE state = 'closed'`)
	if err != nil || len(sps) == 0 {
		return 0, err
	}
	byName := map[string]int64{}
	scope := map[int64]int64{}
	for _, r := range sps {
		byName[migStr(r[1])] = migInt(r[0])
		scope[migInt(r[0])] = migInt(r[2])
	}
	have := map[[2]int64]bool{}
	hr, err := db.rows(`SELECT sprint_id, task_id FROM sprint_tasks`)
	if err != nil {
		return 0, err
	}
	for _, r := range hr {
		have[[2]int64{migInt(r[0]), migInt(r[1])}] = true
	}
	evs, err := db.rows(`SELECT e.id, e.task_id, COALESCE(e.key, ''), COALESCE(e.args, ''), e.text FROM entries e
		WHERE e.kind = 'event' AND (e.args LIKE '%why_sprint_done%' OR e.text LIKE '%(завершён «%') ORDER BY e.id`)
	if err != nil {
		return 0, err
	}
	type cand struct{ sprint, task, event int64 }
	var cands []cand
	for _, r := range evs {
		sid, ok := byName[tailSprintName(migStr(r[2]), migStr(r[3]), migStr(r[4]))]
		if !ok || have[[2]int64{sid, migInt(r[1])}] {
			continue
		}
		have[[2]int64{sid, migInt(r[1])}] = true
		cands = append(cands, cand{sid, migInt(r[1]), migInt(r[0])})
	}
	if len(cands) == 0 {
		return 0, nil
	}
	trs, err := db.rows(`SELECT t.id, t.points, st.category FROM tasks t JOIN task_state st ON st.task_id = t.id`)
	if err != nil {
		return 0, err
	}
	type taskNow struct {
		pts *int
		cat string
	}
	now := map[int64]taskNow{}
	for _, r := range trs {
		var p *int
		if r[1] != nil {
			n := int(migInt(r[1]))
			p = &n
		}
		now[migInt(r[0])] = taskNow{p, migStr(r[2])}
	}
	type est struct {
		event int64
		from  *int
	}
	ests := map[int64][]est{}
	ers, err := db.rows(`SELECT e.id, e.task_id, COALESCE(e.key, ''), COALESCE(e.args, ''), e.text FROM entries e
		WHERE e.kind = 'event' AND (e.args LIKE '%Estimation%' OR e.text LIKE '%Оценка, SP:%') ORDER BY e.id`)
	if err != nil {
		return 0, err
	}
	for _, r := range ers {
		if from, ok := estimateFrom(migStr(r[2]), migStr(r[3]), migStr(r[4])); ok {
			ests[migInt(r[1])] = append(ests[migInt(r[1])], est{migInt(r[0]), from})
		}
	}
	added, lost := 0, 0
	touched := map[int64]bool{}
	for _, c := range cands {
		t, ok := now[c.task]
		if !ok {
			lost++
			continue
		}
		pts := t.pts
		for _, e := range ests[c.task] {
			if e.event > c.event {
				pts = e.from
				break
			}
		}
		cat := t.cat
		if cat == "done" || cat == "cancelled" {
			cat = "active" // на момент закрытия задача была не закончена
		}
		var p any
		if pts != nil {
			p = *pts
		}
		if err := db.exec(`INSERT INTO sprint_tasks(sprint_id, task_id, points, category) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			c.sprint, c.task, p, cat); err != nil {
			return added, err
		}
		added++
		touched[c.sprint] = true
	}
	for sid := range touched {
		sum, err := db.rows(`SELECT COALESCE(SUM(points), 0) FROM sprint_tasks WHERE sprint_id = ? AND category <> 'cancelled'`, sid)
		if err != nil {
			return added, err
		}
		if got := migInt(sum[0][0]); scope[sid] >= 0 && got != scope[sid] {
			log.Printf("миграция хвостов закрытых спринтов: спринт №%d — объём %d SP, а по составу %d SP", sid, scope[sid], got)
		}
	}
	if added > 0 || lost > 0 {
		log.Printf("миграция хвостов закрытых спринтов: добавлено %d, удалённых задач (не восстановить) %d", added, lost)
	}
	return added, nil
}

func restoreClosedTailsSQLite(ctx context.Context, tx *sql.Tx) error {
	_, err := restoreClosedTails(sqlRunner{ctx, tx})
	return err
}

func restoreClosedTailsPG(ctx context.Context, tx pgx.Tx) error {
	if _, err := restoreClosedTails(pgxRunner{ctx, tx}); err != nil {
		return fmt.Errorf("closed sprint tails: %w", err)
	}
	return nil
}
