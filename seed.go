package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Разовый импорт из docs/status-current.md трекера в работающий сервис через REST.
// Таблицы «Задачи», «Выпуск в сторы», «Решения владельца» разбираются из файла
// (статус, «Где», «Следующий шаг», «Кто», «Рекомендация»), а то, чего в файле
// нет — короткий заголовок, проект, первичная оценка, связи — лежит в seedPlan
// ниже. Оценки ставятся вторым шагом с пометкой «оценка агента», чтобы в журнале
// было видно, что это не решение владельца.
//
// Идемпотентно по заголовку: существующая задача не создаётся и не правится,
// связи повторно не дублируются (повтор связи — не событие).

const seedAuthor = "seed"

type seedItem struct {
	Title    string
	Project  string
	Prio     string
	Points   int // 0 — без оценки (эпик: у него сумма подзадач)
	Value    int
	Tags     []string
	Assignee string
	Status   string // если пусто — из эмодзи в файле
	Desc     string // для задач, которых в файле нет строкой
	Links    [][2]string
}

// Ключи: номер строки «Задачи», R1…R6, D1…D4 и две задачи, которых в таблицах
// нет, но которые из файла следуют: NET (стенды недоступны вне домашней сети)
// и EPIC (выпуск в сторы — родитель для R1–R6).
var seedOrder = []string{"NET", "EPIC", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11",
	"R1", "R2", "R3", "R4", "R5", "R6", "D1", "D2", "D3", "D4"}

var seedPlan = map[string]seedItem{
	"NET": {Title: "Ноутбук вне домашней сети: стенды 101/103 недоступны", Project: "infra", Prio: "P1", Points: 1, Value: 5,
		Tags: []string{"стенд"}, Assignee: owner, Status: "waiting_owner",
		Desc: "Пока ноутбук не в домашней сети, 101 и 103 недоступны, и прогоны на стенде ждут.\n\n" +
			"Закройте, когда сеть вернётся: заблокированные задачи получат событие «блокеров не осталось»."},
	"EPIC": {Title: "Выпуск в сторы (Google Play и App Store)", Project: "release", Prio: "P1", Value: 5,
		Tags: []string{"эпик", "store"}, Status: "in_progress",
		Desc: "Эпик: блокеры выпуска R1–R6 и решения §4 плана. Полный план — `docs/release-stores-v1.md` (tracker)."},
	"1": {Title: "E2E-тесты пушей: поддельный FCM, eventId, MAIL, «Звук вокруг», токены", Project: "tracker-backend", Prio: "P1",
		Points: 5, Value: 4, Tags: []string{"push", "tests"}, Links: [][2]string{{"blocked_by", "NET"}}},
	"2": {Title: "Настройка tracker.push.fcm.base-url (адрес FCM для тестов)", Project: "tracker-backend", Prio: "P2",
		Points: 2, Value: 3, Tags: []string{"push"}, Links: [][2]string{{"blocked_by", "1"}}},
	"3": {Title: "Расхождение: токен ребёнка при INVALID_ARGUMENT от FCM", Project: "tracker-backend", Prio: "P2",
		Points: 2, Value: 3, Tags: []string{"push", "spec"}, Links: [][2]string{{"relates_to", "1"}}},
	"4": {Title: "Разбор конкурентов: задания и награды (Гусяра 1.0.7, Tigrow 2.022)", Project: "research", Prio: "P2",
		Points: 3, Value: 3, Tags: []string{"rewards"}, Links: [][2]string{{"blocks", "D3"}}},
	"5": {Title: "MAIL → синхронизация ящика у ребёнка: проверить на телефоне", Project: "child-android", Prio: "P1",
		Points: 1, Value: 4, Tags: []string{"push", "телефон"}, Assignee: owner},
	"6": {Title: "Дедупликация «пуш + опрос» (eventId): проверить на телефоне", Project: "parent-app", Prio: "P1",
		Points: 1, Value: 4, Tags: []string{"push", "телефон"}, Assignee: owner, Links: [][2]string{{"relates_to", "5"}}},
	"7": {Title: "Пуш при закрытом приложении родителя и в Doze", Project: "parent-app", Prio: "P1",
		Points: 1, Value: 4, Tags: []string{"push", "телефон"}, Assignee: owner, Links: [][2]string{{"relates_to", "6"}}},
	"8": {Title: "Удалить тестовую семью Test1 на проде", Project: "infra", Prio: "P3",
		Points: 1, Value: 2, Tags: []string{"prod"}, Links: [][2]string{{"blocked_by", "5"}, {"blocked_by", "6"}, {"blocked_by", "7"}}},
	"9": {Title: "Подсказка на пустом блоке «Сегодня» у ребёнка", Project: "child-android", Prio: "P3",
		Points: 1, Value: 2, Tags: []string{"ux"}, Assignee: owner},
	"10": {Title: "Живой чат: окно MAIL 20 с тормозит второе сообщение", Project: "tracker-backend", Prio: "P2",
		Points: 3, Value: 3, Tags: []string{"push", "chat"}, Assignee: owner, Links: [][2]string{{"relates_to", "5"}}},
	"11": {Title: "Упомянуть tracker.push.fcm.base-url в спеке (ambient_v1.push.transport)", Project: "protocol", Prio: "P3",
		Points: 1, Value: 2, Tags: []string{"spec"}, Links: [][2]string{{"blocked_by", "2"}}},
	"R1": {Title: "R1: домен для Barys — политика, App Links, удаление аккаунта, API по имени", Project: "release", Prio: "P0",
		Points: 5, Value: 5, Tags: []string{"store", "домен"}, Assignee: owner,
		Links: [][2]string{{"subtask_of", "EPIC"}, {"relates_to", "D4"}}},
	"R2": {Title: "R2: аккаунты Play и Apple, ключи загрузки", Project: "release", Prio: "P0",
		Points: 2, Value: 5, Tags: []string{"store"}, Assignee: owner,
		Links: [][2]string{{"subtask_of", "EPIC"}, {"relates_to", "D4"}}},
	"R3": {Title: "R3: «Защита от удаления» — главный риск отказа в Play", Project: "release", Prio: "P1",
		Points: 2, Value: 4, Tags: []string{"store", "policy"}, Assignee: owner,
		Links: [][2]string{{"subtask_of", "EPIC"}, {"relates_to", "D4"}}},
	"R4": {Title: "R4: демо-семья и бессрочный код привязки для ревью", Project: "release", Prio: "P1",
		Points: 3, Value: 4, Tags: []string{"store"}, Assignee: "claude",
		Links: [][2]string{{"subtask_of", "EPIC"}, {"blocked_by", "D4"}}},
	"R5": {Title: "R5: iOS — push entitlement, расширение уведомлений, PUSH_EVENT, подпись, Sign in with Apple", Project: "release", Prio: "P1",
		Points: 8, Value: 4, Tags: []string{"store", "ios"}, Assignee: "claude",
		Links: [][2]string{{"subtask_of", "EPIC"}, {"blocked_by", "R2"}}},
	"R6": {Title: "R6: закрытый тест Play — 12 тестировщиков × 14 дней на приложение", Project: "release", Prio: "P1",
		Points: 3, Value: 5, Tags: []string{"store"}, Assignee: owner,
		Links: [][2]string{{"subtask_of", "EPIC"}, {"blocked_by", "R2"}}},
	"D1": {Title: "D1: на 409 для SOS/OK пересылать нажатие с новым id (B1)", Project: "release", Prio: "P1",
		Points: 2, Value: 4, Tags: []string{"решение"}, Assignee: owner, Links: [][2]string{{"relates_to", "EPIC"}}},
	"D2": {Title: "D2: текст согласия v2 и повторное согласие (C-2)", Project: "release", Prio: "P2",
		Points: 2, Value: 3, Tags: []string{"решение"}, Assignee: owner},
	"D3": {Title: "D3: B.29 — баллы, награды, мечты", Project: "research", Prio: "P2",
		Points: 2, Value: 3, Tags: []string{"решение", "rewards"}, Assignee: owner},
	"D4": {Title: "D4: решения §4 плана релиза (17 пунктов)", Project: "release", Prio: "P0",
		Points: 3, Value: 5, Tags: []string{"решение", "store"}, Assignee: owner, Links: [][2]string{{"subtask_of", "EPIC"}}},
}

// statusFromEmoji: если в ячейке несколько значков, побеждает самый «стоящий».
func statusFromEmoji(cell string) string {
	for _, m := range []struct{ e, s string }{
		{"⏸", "blocked"}, {"❓", "waiting_owner"}, {"📱", "waiting_device"},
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
	var list struct{ Tasks []Task }
	if err := cl.do("GET", "/api/tasks?include_archived=1", nil, &list); err != nil {
		return err
	}
	byTitle := map[string]int64{}
	for _, t := range list.Tasks {
		byTitle[t.Title] = t.ID
	}
	// Проекты теперь сущности: недостающие заводятся (с процессом по умолчанию).
	var projs struct{ Projects []Project }
	if err := cl.do("GET", "/api/projects?include_archived=1", nil, &projs); err != nil {
		return err
	}
	known := map[string]bool{}
	for _, p := range projs.Projects {
		known[p.Key] = true
	}
	ids := map[string]int64{}
	created := 0
	for _, key := range seedOrder {
		plan := seedPlan[key]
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
			if err := cl.do("POST", "/api/projects", map[string]any{"key": plan.Project, "author": seedAuthor}, nil); err != nil {
				return fmt.Errorf("проект %s: %w", plan.Project, err)
			}
			known[plan.Project] = true
		}
		var t Task
		if err := cl.do("POST", "/api/tasks", map[string]any{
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
		if err := cl.do("PATCH", fmt.Sprintf("/api/tasks/%d", t.ID), patch, nil); err != nil {
			return fmt.Errorf("%s оценка: %w", key, err)
		}
		fmt.Printf("  %-4s создана #%d [%s] %s\n", key, t.ID, status, plan.Title)
	}
	if dry {
		return nil
	}
	links := 0
	for _, key := range seedOrder {
		for _, l := range seedPlan[key].Links {
			from, to := ids[key], ids[l[1]]
			if from == 0 || to == 0 {
				continue
			}
			if err := cl.do("POST", fmt.Sprintf("/api/tasks/%d/links", from),
				map[string]any{"type": l[0], "to": to, "author": seedAuthor}, nil); err != nil {
				return fmt.Errorf("связь %s %s %s: %w", key, l[0], l[1], err)
			}
			links++
		}
	}
	fmt.Printf("создано задач: %d, всего в плане: %d, связей проверено: %d\n", created, len(ids), links)
	return nil
}
