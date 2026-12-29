package store

import (
	"bytes"
	"encoding/json"
	"log"
	"slices"
	"strconv"
	"strings"
)

// У removed статуса уже нет, заново заведённый с тем же ключом — не он.
var wfStatusAudit = []string{"au.wf_status_added", "au.wf_status_renamed", "au.wf_status_cat", "au.wf_status_color",
	"au.wf_status_wip", "au.wf_status_queue"}

type journalIDStats struct {
	Rows, Changed int
	Args, Done    int
	Left          int
}

type wfKey struct {
	wf  int64
	key string
}

type statusIndex struct {
	id    map[wfKey]int64 // (процесс, ключ) → номер
	label map[int64]string
	wfOf  map[string]int64
}

func loadStatusIndex(db pgxRunner) (*statusIndex, error) {
	ix := &statusIndex{id: map[wfKey]int64{}, label: map[int64]string{}, wfOf: map[string]int64{}}
	rs, err := db.rows(`SELECT id, workflow_id, key, label FROM workflow_statuses`)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		ix.id[wfKey{migInt(r[1]), migStr(r[2])}] = migInt(r[0])
		ix.label[migInt(r[0])] = migStr(r[3])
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

// Записанный процесс — точное указание. Без него берётся процесс проекта задачи, но только если записанная подпись совпала с нынешней: иначе рендер изменился бы, а ключ мог быть из другого процесса.
func (ix *statusIndex) resolve(wf int64, key, label string, fallback int64) (id, in int64) {
	if wf != 0 {
		id, ok := ix.id[wfKey{wf, key}]
		if ok {
			return id, wf
		}
		return 0, 0
	}
	if id, ok := ix.id[wfKey{fallback, key}]; ok && fallback != 0 && ix.label[id] == label {
		return id, fallback
	}
	return 0, 0
}

func numOf(v any) int64 {
	n, _ := v.(json.Number)
	i, _ := n.Int64()
	return i
}

// subjectWF — процесс записи настроек, taskWF — процесс проекта задачи.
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
			label, _ := x["l"].(string)
			if id, in := ix.resolve(numOf(x["wf"]), key, label, taskWF); id != 0 {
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
			if slices.Contains(wfStatusAudit, key) && len(args) > 0 && subjectWF != 0 {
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

func journalStatusIDs(db pgxRunner) (journalIDStats, error) {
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
		if err := convertRow(db, ix, &st, false, migInt(r[0]), migStr(r[2]), 0, taskWF); err != nil {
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
		if err := convertRow(db, ix, &st, true, migInt(r[0]), migStr(r[2]), wf, 0); err != nil {
			return st, err
		}
	}
	return st, nil
}

func convertRow(db pgxRunner, ix *statusIndex, st *journalIDStats, audit bool, id int64, raw string, subjectWF, taskWF int64) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var args []any
	if err := dec.Decode(&args); err != nil {
		return nil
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
	out := strings.TrimRight(b.String(), "\n")
	if audit {
		return db.exec(`UPDATE audit SET args = ? WHERE id = ?`, out, id)
	}
	return db.exec(`UPDATE entries SET args = ? WHERE id = ?`, out, id)
}

func logJournalIDs(st journalIDStats) {
	if st.Args == 0 {
		return
	}
	log.Printf("журнал: статусы номером — записей %d, изменено %d; аргументов %d, переведено %d, оставлено с пометкой %d",
		st.Rows, st.Changed, st.Args, st.Done, st.Left)
}
