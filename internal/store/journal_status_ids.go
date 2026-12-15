package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Миграция журнала задач и журнала настроек: статус в аргументах записи — номером. Процесс берётся из записи, а если
// в нём такого ключа уже нет (или процесса в записи не было) — из проекта задачи на момент миграции. Статус, которого
// нигде нет, остаётся прежним (ключ и подпись в записи целы) с пометкой "u":1. Повторный запуск ничего не меняет:
// записанное номером пропускается.

type journalIDStats struct {
	Rows, Changed int // записей с аргументами-статусами и из них изменённых
	Args, Done    int // аргументов-статусов всего и переведённых номером
	Left          int // оставлено с пометкой
}

type wfKey struct {
	wf  int64
	key string
}

type statusIndex struct {
	id   map[wfKey]int64  // (процесс, ключ) → номер
	wfOf map[string]int64 // проект → процесс
}

func loadStatusIndex(db migRunner) (*statusIndex, error) {
	ix := &statusIndex{id: map[wfKey]int64{}, wfOf: map[string]int64{}}
	rs, err := db.rows(`SELECT id, workflow_id, key FROM workflow_statuses`)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		ix.id[wfKey{migInt(r[1]), migStr(r[2])}] = migInt(r[0])
	}
	ps, err := db.rows(`SELECT key, workflow_id FROM projects`)
	if err != nil {
		return nil, err
	}
	for _, r := range ps {
		ix.wfOf[migStr(r[0])] = migInt(r[1])
	}
	return ix, nil
}

// resolve — номер статуса и процесс, в котором он найден; fallback — процесс проекта задачи (0 — нет).
func (ix *statusIndex) resolve(wf int64, key string, fallback int64) (id, in int64) {
	for _, w := range []int64{wf, fallback} {
		if w == 0 {
			continue
		}
		if id, ok := ix.id[wfKey{w, key}]; ok {
			return id, w
		}
	}
	return 0, 0
}

func numOf(v any) int64 {
	n, _ := v.(json.Number)
	i, _ := n.Int64()
	return i
}

// convert переписывает статусы в разобранных аргументах на месте; subjectWF — процесс записи настроек,
// taskWF — процесс проекта задачи.
func (ix *statusIndex) convert(v any, subjectWF, taskWF int64, st *journalIDStats, changed *bool) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			ix.convert(e, subjectWF, taskWF, st, changed)
		}
	case map[string]any:
		switch x["$"] {
		case "s":
			st.Args++
			if numOf(x["id"]) != 0 {
				st.Done++
				break
			}
			key, _ := x["k"].(string)
			if id, in := ix.resolve(numOf(x["wf"]), key, taskWF); id != 0 {
				x["id"], x["wf"] = id, in
				delete(x, "u")
				st.Done++
				*changed = true
			} else {
				if x["u"] == nil {
					x["u"] = 1
					*changed = true
				}
				st.Left++
			}
		case "m":
			key, _ := x["k"].(string)
			args, _ := x["a"].([]any)
			if strings.HasPrefix(key, "au.wf_status_") && len(args) > 0 && subjectWF != 0 {
				if k, ok := args[0].(string); ok {
					args[0] = ix.statusKeyArg(k, subjectWF, st)
					*changed = true
				}
			}
			ix.convert(args, subjectWF, taskWF, st, changed)
		case "p":
			ix.convert(x["a"], subjectWF, taskWF, st, changed)
		}
	}
}

// statusKeyArg — ключ статуса в записи настроек как аргумент-статус; нет такого — ключ с пометкой.
func (ix *statusIndex) statusKeyArg(key string, wf int64, st *journalIDStats) any {
	st.Args++
	m := map[string]any{"$": "sk", "wf": wf, "k": key}
	if id, ok := ix.id[wfKey{wf, key}]; ok {
		m["id"] = id
		st.Done++
	} else {
		m["u"] = 1
		st.Left++
	}
	return m
}

func journalStatusIDs(db migRunner) (journalIDStats, error) {
	var st journalIDStats
	ix, err := loadStatusIndex(db)
	if err != nil {
		return st, err
	}
	tp, err := db.rows(`SELECT id, COALESCE(project, '') FROM tasks`)
	if err != nil {
		return st, err
	}
	projectOf := make(map[int64]string, len(tp))
	for _, r := range tp {
		projectOf[migInt(r[0])] = migStr(r[1])
	}
	rows, err := db.rows(`SELECT id, task_id, args FROM entries WHERE kind = 'event' AND args LIKE '%"$":"s"%' ORDER BY id`)
	if err != nil {
		return st, err
	}
	for _, r := range rows {
		taskWF := ix.wfOf[projectOf[migInt(r[1])]]
		if err := convertRow(db, ix, &st, `UPDATE entries SET args = ? WHERE id = ?`, migInt(r[0]), migStr(r[2]), 0, taskWF); err != nil {
			return st, err
		}
	}
	rows, err = db.rows(`SELECT id, subject, args FROM audit WHERE args LIKE '%au.wf_status_%' ORDER BY id`)
	if err != nil {
		return st, err
	}
	for _, r := range rows {
		var wf int64
		if rest, ok := strings.CutPrefix(migStr(r[1]), "workflow:"); ok {
			wf, _ = strconv.ParseInt(rest, 10, 64)
		}
		if err := convertRow(db, ix, &st, `UPDATE audit SET args = ? WHERE id = ?`, migInt(r[0]), migStr(r[2]), wf, 0); err != nil {
			return st, err
		}
	}
	return st, nil
}

func convertRow(db migRunner, ix *statusIndex, st *journalIDStats, upd string, id int64, raw string, subjectWF, taskWF int64) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var args []any
	if err := dec.Decode(&args); err != nil {
		return nil // битые аргументы читаются запасным текстом, как и раньше
	}
	before, changed := st.Args, false
	ix.convert(args, subjectWF, taskWF, st, &changed)
	if st.Args > before {
		st.Rows++
	}
	if !changed {
		return nil
	}
	var b bytes.Buffer
	if err := json.NewEncoder(&b).Encode(args); err != nil {
		return err
	}
	st.Changed++
	return db.exec(upd, strings.TrimRight(b.String(), "\n"), id)
}

func logJournalIDs(st journalIDStats) {
	log.Printf("журнал: статусы номером — записей %d, изменено %d; аргументов %d, переведено %d, оставлено с пометкой %d",
		st.Rows, st.Changed, st.Args, st.Done, st.Left)
}

func journalStatusIDsSQLite(ctx context.Context, tx *sql.Tx) error {
	st, err := journalStatusIDs(sqlRunner{ctx, tx})
	if err == nil {
		logJournalIDs(st)
	}
	return err
}

func journalStatusIDsPG(ctx context.Context, tx pgx.Tx) error {
	st, err := journalStatusIDs(pgxRunner{ctx, tx})
	if err != nil {
		return fmt.Errorf("journal status ids: %w", err)
	}
	logJournalIDs(st)
	return nil
}
