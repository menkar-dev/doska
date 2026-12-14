package web

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Список задач, включая давно закрытые, кодируется в JSON через DTO (модель задачи сама не кодируется).
func TestTaskListEncodesViaDTO(t *testing.T) {
	_, s, _ := bulkServer(t)
	ts, err := service.New(s).Tasks().List(context.Background(), store.Filter{IncludeArchived: true})
	if err != nil || len(ts) == 0 {
		t.Fatalf("список: %v, %d", err, len(ts))
	}
	if _, err := json.Marshal(service.NewTaskDTOs(ts)); err != nil {
		t.Fatalf("JSON списка: %v", err)
	}
}
