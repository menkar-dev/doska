package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// Снимок работы импортёра: всё, что runSeed отправляет на доску (проекты, метки,
// статусы, оценки, связи) и что печатает. Золотой файл снят с Go-литерала seedPlan
// до переноса плана в seed_plan.json; пересъёмка — SEED_UPDATE=1.

var seedDateRE = regexp.MustCompile(`\(импорт \d\d\.\d\d\.\d{4}\)`)

func seedRecord(t *testing.T, dry bool) string {
	t.Helper()
	var mu sync.Mutex
	var log strings.Builder
	next := 100
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/tasks"):
			io.WriteString(w, `{"Tasks":[{"ID":1,"Title":"D2: текст согласия v2 и повторное согласие (C-2)"}]}`)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/projects"):
			io.WriteString(w, `{"Projects":[{"Key":"infra"}]}`)
		default:
			var body map[string]any
			_ = json.Unmarshal(b, &body)
			if d, ok := body["description"].(string); ok {
				body["description"] = seedDateRE.ReplaceAllString(d, "(импорт <дата>)")
			}
			nb, _ := json.Marshal(body) // ключи сортируются — вывод стабилен
			fmt.Fprintf(&log, "%s %s %s\n", r.Method, r.URL.Path, nb)
			if r.Method == "POST" && r.URL.Path == "/api/tasks" {
				next++
				fmt.Fprintf(w, `{"ID":%d,"Status":"todo"}`, next)
				return
			}
			io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()

	old := os.Stdout
	pr, pw, _ := os.Pipe()
	os.Stdout = pw
	done := make(chan string)
	go func() { b, _ := io.ReadAll(pr); done <- string(b) }()
	err := runSeed("testdata/seed_status_current.md", srv.URL, dry)
	pw.Close()
	os.Stdout = old
	out := <-done
	if err != nil {
		t.Fatal(err)
	}
	return "--- stdout\n" + out + "--- requests\n" + log.String()
}

func TestSeedOutputMatchesSnapshot(t *testing.T) {
	for _, c := range []struct {
		name string
		dry  bool
	}{{"dry", true}, {"apply", false}} {
		t.Run(c.name, func(t *testing.T) {
			got := seedRecord(t, c.dry)
			path := "testdata/seed_" + c.name + ".golden"
			if os.Getenv("SEED_UPDATE") == "1" {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
				t.Fatalf("вывод импортёра разошёлся со снимком %s:\n%s", path, got)
			}
		})
	}
}

func TestSeedPlanParsesStrictly(t *testing.T) {
	p, err := loadSeedPlan(seedPlanJSON)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Order) != 23 || len(p.Items) != 23 {
		t.Fatalf("ожидалось 23 записи, order=%d items=%d", len(p.Order), len(p.Items))
	}
	if _, err := loadSeedPlan([]byte(`{"order":[],"items":{},"лишнее":1}`)); err == nil {
		t.Fatal("неизвестное поле верхнего уровня должно отвергаться")
	}
	if _, err := loadSeedPlan([]byte(`{"order":["A"],"items":{"A":{"title":"t","опечатка":1}}}`)); err == nil {
		t.Fatal("неизвестное поле записи должно отвергаться")
	}
	if _, err := loadSeedPlan([]byte(`{"order":["A","B"],"items":{"A":{"title":"t"}}}`)); err == nil {
		t.Fatal("ключ order без записи должен отвергаться")
	}
	if _, err := loadSeedPlan([]byte(`{"order":["A"],"items":{"A":{"links":[{"type":"blocks","to":"Z"}]}}}`)); err == nil {
		t.Fatal("связь на неизвестный ключ должна отвергаться")
	}
}
