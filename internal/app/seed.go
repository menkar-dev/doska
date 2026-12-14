package app

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Разовый импорт из docs/status-current.md трекера через REST: таблицы разбираются из файла,
// остальное (заголовок, проект, метки, оценка, связи) — в seed_plan.json (go:embed).
// Идемпотентно по заголовку.

const seedAuthor = "seed"

// seedItem — запись плана из seed_plan.json (рядом с этим файлом).
type seedItem struct {
	Title    string     `json:"title"`
	Project  string     `json:"project"`
	Prio     string     `json:"priority"`
	Points   int        `json:"points"` // 0 — без оценки (эпик: у него сумма подзадач)
	Value    int        `json:"value"`
	Tags     []string   `json:"tags"`
	Assignee string     `json:"assignee"`
	Status   string     `json:"status"`      // если пусто — из эмодзи в файле
	Desc     string     `json:"description"` // для задач, которых в файле нет строкой
	Links    []seedLink `json:"links"`
}

type seedLink struct {
	Type string `json:"type"`
	To   string `json:"to"`
}

// seedPlanFile — план импорта: порядок и записи по ключам.
type seedPlanFile struct {
	Order []string            `json:"order"`
	Items map[string]seedItem `json:"items"`
}

//go:embed seed_plan.json
var seedPlanJSON []byte

// loadSeedPlan разбирает встроенный план строго: неизвестное поле, ключ порядка
// без записи и связь на несуществующий ключ — ошибка, а не молчаливый пропуск.
func loadSeedPlan(raw []byte) (seedPlanFile, error) {
	var p seedPlanFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, fmt.Errorf("seed_plan.json: %w", err)
	}
	if dec.More() {
		return p, fmt.Errorf("seed_plan.json: лишние данные после документа")
	}
	for _, key := range p.Order {
		it, ok := p.Items[key]
		if !ok {
			return p, fmt.Errorf("seed_plan.json: ключ %q из order без записи", key)
		}
		for _, l := range it.Links {
			if _, ok := p.Items[l.To]; !ok {
				return p, fmt.Errorf("seed_plan.json: %s: связь %s на неизвестный ключ %q", key, l.Type, l.To)
			}
		}
	}
	return p, nil
}

// statusFromEmoji: если в ячейке несколько значков, побеждает самый «стоящий».
func statusFromEmoji(cell string) string {
	for _, m := range []struct{ e, s string }{
		{"⏸", "todo"}, {"❓", "waiting_owner"}, {"📱", "waiting_device"},
		{"🔄", "in_progress"}, {"📋", "todo"}, {"✅", "done"},
	} {
		if strings.Contains(cell, m.e) {
			return m.s
		}
	}
	return "todo"
}

type seedRow struct {
	Key    string
	Status string
	Desc   string
	Refs   string
}

// parseStatusDoc разбирает три таблицы файла в строки по ключам.
func parseStatusDoc(r io.Reader, source string) (map[string]seedRow, error) {
	out := map[string]seedRow{}
	section := ""
	header := true
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "## ") {
			h := strings.TrimPrefix(line, "## ")
			switch {
			case strings.HasPrefix(h, "Задачи"):
				section = "tasks"
			case strings.HasPrefix(h, "Выпуск в сторы"):
				section = "release"
			case strings.HasPrefix(h, "Решения владельца"):
				section = "decisions"
			default:
				section = ""
			}
			header = true
			continue
		}
		if section == "" || !strings.HasPrefix(line, "|") {
			if line == "" {
				header = true
			}
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if header || strings.HasPrefix(cells[0], "---") {
			header = false
			continue
		}
		key := cells[0]
		src := fmt.Sprintf("Источник: %s, раздел «%s», строка %s (импорт %s).", source,
			map[string]string{"tasks": "Задачи", "release": "Выпуск в сторы", "decisions": "Решения владельца"}[section],
			key, time.Now().Format("02.01.2006"))
		switch {
		case section == "tasks" && len(cells) >= 5:
			out[key] = seedRow{Key: key, Status: statusFromEmoji(cells[2]),
				Desc: fmt.Sprintf("%s\n\n**Где:** %s\n\n**Следующий шаг:** %s\n\n%s", cells[1], cells[3], cells[4], src),
				Refs: cells[3]}
		case section == "release" && len(cells) >= 4:
			out[key] = seedRow{Key: key, Status: statusFromEmoji(cells[2]),
				Desc: fmt.Sprintf("%s\n\n**Кто:** %s\n\nПолный план — `docs/release-stores-v1.md` (tracker).\n\n%s", cells[1], cells[3], src),
				Refs: "docs/release-stores-v1.md"}
		case section == "decisions" && len(cells) >= 3:
			out[key] = seedRow{Key: key, Status: "waiting_owner",
				Desc: fmt.Sprintf("%s\n\n**Рекомендация:** %s\n\n%s", cells[1], cells[2], src)}
		}
	}
	return out, sc.Err()
}

type seedClient struct {
	base string
	c    http.Client
}

func (s *seedClient) do(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, s.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := strings.TrimSpace(os.Getenv("TASKBOARD_TOKEN")); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := s.c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func runSeed(file, base string, dry bool) error {
	planFile, err := loadSeedPlan(seedPlanJSON)
	if err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	rows, err := parseStatusDoc(f, "tracker docs/status-current.md")
	if err != nil {
		return err
	}
	cl := &seedClient{base: strings.TrimRight(base, "/"), c: http.Client{Timeout: 15 * time.Second}}
	var tasks []store.Task
	if err := seedAll(cl, "/api/v1/issues?include_archived=1", &tasks); err != nil {
		return err
	}
	byTitle := map[string]int64{}
	for _, t := range tasks {
		byTitle[t.Title] = t.ID
	}
	// Проекты теперь сущности: недостающие заводятся (с процессом по умолчанию).
	var projs []service.ProjectDTO
	if err := seedAll(cl, "/api/v1/projects?include_archived=1", &projs); err != nil {
		return err
	}
	known := map[string]bool{}
	for _, p := range projs {
		known[p.Key] = true
	}
	ids := map[string]int64{}
	created := 0
	for _, key := range planFile.Order {
		plan := planFile.Items[key]
		row, inDoc := rows[key]
		if !inDoc && plan.Desc == "" {
			fmt.Printf("  %-4s нет в файле — пропускаю\n", key)
			continue
		}
		if id, ok := byTitle[plan.Title]; ok {
			ids[key] = id
			fmt.Printf("  %-4s уже есть: #%d %s\n", key, id, plan.Title)
			continue
		}
		status := plan.Status
		if status == "" {
			status = row.Status
		}
		desc := plan.Desc
		if inDoc {
			desc = row.Desc
		}
		if dry {
			fmt.Printf("  %-4s создам [%s] %s\n", key, status, plan.Title)
			continue
		}
		if plan.Project != "" && !known[plan.Project] {
			if err := cl.do("POST", "/api/v1/projects", map[string]any{"key": plan.Project, "author": seedAuthor}, nil); err != nil {
				return fmt.Errorf("проект %s: %w", plan.Project, err)
			}
			known[plan.Project] = true
		}
		var t store.Task
		if err := cl.do("POST", "/api/v1/issues", map[string]any{
			"title": plan.Title, "description": desc, "project": plan.Project,
			"assignee": plan.Assignee, "refs": row.Refs, "tags": plan.Tags, "author": seedAuthor,
			"create_labels": true,
		}, &t); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		ids[key] = t.ID
		created++
		// Создаётся задача только в бэклоге; статус из файла — обычным переходом.
		patch := map[string]any{"priority": plan.Prio, "value": plan.Value, "author": seedAuthor, "reason": "оценка агента"}
		if status != "" && status != t.Status {
			patch["status"] = status
		}
		note := fmt.Sprintf("Оценка агента при импорте: %s", plan.Prio)
		if plan.Points > 0 {
			patch["estimate"] = plan.Points
			note += fmt.Sprintf(", %d SP", plan.Points)
		} else {
			note += ", своей оценки нет — сумма по подзадачам"
		}
		note += fmt.Sprintf(", ценность %d. Первичная прикидка — поправьте, если не так.", plan.Value)
		patch["comment"] = note
		if err := cl.do("PATCH", fmt.Sprintf("/api/v1/issues/%d", t.ID), patch, nil); err != nil {
			return fmt.Errorf("%s оценка: %w", key, err)
		}
		fmt.Printf("  %-4s создана #%d [%s] %s\n", key, t.ID, status, plan.Title)
	}
	if dry {
		return nil
	}
	links := 0
	for _, key := range planFile.Order {
		for _, l := range planFile.Items[key].Links {
			from, to := ids[key], ids[l.To]
			if from == 0 || to == 0 {
				continue
			}
			if err := cl.do("POST", fmt.Sprintf("/api/v1/issues/%d/links", from),
				map[string]any{"type": l.Type, "to": to, "author": seedAuthor}, nil); err != nil {
				return fmt.Errorf("связь %s %s %s: %w", key, l.Type, l.To, err)
			}
			links++
		}
	}
	fmt.Printf("создано задач: %d, всего в плане: %d, связей проверено: %d\n", created, len(ids), links)
	return nil
}

// seedAll читает коллекцию v1 до конца: страницы по 500, пока есть next_cursor.
func seedAll[T any](cl *seedClient, path string, out *[]T) error {
	cursor := ""
	for {
		url := path + "&limit=500"
		if cursor != "" {
			url += "&cursor=" + neturl.QueryEscape(cursor)
		}
		var page struct {
			Items      []T     `json:"items"`
			NextCursor *string `json:"next_cursor"`
		}
		if err := cl.do("GET", url, nil, &page); err != nil {
			return err
		}
		*out = append(*out, page.Items...)
		if page.NextCursor == nil {
			return nil
		}
		cursor = *page.NextCursor
	}
}
