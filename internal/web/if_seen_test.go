package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Два сохранения с одним if_seen: проходит ровно одно. При создании спринта сверять не с чем.
func TestIfSeenConcurrentSavesDOSKA268(t *testing.T) {
	srv := newTestServer(t)
	var sp service.SprintDTO
	json.Unmarshal(call(t, srv, "POST", "/api/v1/sprints", map[string]any{"name": "Прежний", "if_seen": map[string]string{"name": "x"}}, 201), &sp)
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, name := range []string{"Первый", "Второй"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, _ := json.Marshal(map[string]any{"name": name, "if_seen": map[string]string{"name": "Прежний"}})
			req, _ := http.NewRequest("PATCH", srv.URL+"/api/v1/sprints/"+store.Itoa(sp.ID), bytes.NewReader(b))
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			codes[i] = resp.StatusCode
		}()
	}
	wg.Wait()
	if codes[0]+codes[1] != 200+409 {
		t.Fatalf("ответы %v, ждали один 200 и один 409", codes)
	}
}
