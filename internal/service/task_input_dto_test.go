package service

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

// Форма JSON входов записи — контракт REST и MCP: DTO читает то же, что модель сценария, и отдаёт её без потерь.

func TestTaskPatchDTOReadsLikeModel(t *testing.T) {
	for _, body := range []string{
		`{"status":"done","author":"a","comment":"c","if_updated_at":"2026-12-01T10:00:00.000Z"}`,
		`{"priority":1,"estimate":"5","value":"3","parent":"TSK-3","tags":["a","b"]}`,
		`{"parent":null,"sprint":"backlog","remaining_hours":0,"fields":{"cf_dod":{"check":["x"]}}}`,
		`{"estimate_hours":2.5,"create_labels":true,"ack_warnings":true,"reason":"r"}`,
	} {
		var dto TaskPatchDTO
		var m issue.Patch
		if err := json.Unmarshal([]byte(body), &dto); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if !reflect.DeepEqual(dto.model(), m) {
			t.Errorf("%s: DTO даёт %+v, модель %+v", body, dto.model(), m)
		}
	}
}

func TestTaskPatchDTORefusesLikeModel(t *testing.T) {
	for _, body := range []string{`{"nope":1}`, `{"title":"a"} {}`, `{"estimate":"много"}`} {
		var dto TaskPatchDTO
		var m issue.Patch
		e1, e2 := json.Unmarshal([]byte(body), &dto), json.Unmarshal([]byte(body), &m)
		if (e1 == nil) != (e2 == nil) || (e1 != nil && e1.Error() != e2.Error()) {
			t.Errorf("%s: DTO — %v, модель — %v", body, e1, e2)
		}
	}
}

func TestTaskCreateAndBulkDTOKeepTheShape(t *testing.T) {
	create := `{"type":"bug","title":"t","status":"todo","project":"p","priority":"P1","tags":["x"],"estimate":3,"estimate_hours":1.5,
		"value":2,"author":"a","parent":4,"blocked_by":[5,6],"create_labels":true,"ack_warnings":true,"start_date":"2026-12-01","due":"2026-12-09"}`
	var c TaskCreateDTO
	var cm issue.NewTask
	if err := json.Unmarshal([]byte(create), &c); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(create), &cm); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.model(), cm) {
		t.Errorf("создание: DTO %+v, модель %+v", c.model(), cm)
	}
	for _, body := range []string{
		`{"status":"done","assignee":"","sprint":"backlog","parent":"TSK-3","add_labels":["a"],"estimate":0,"dry_run":true}`,
		`{"category":"done","parent":12,"remove_labels":["b"],"ack_warnings":true,"comment":"c","author":"a"}`,
	} {
		var b TaskBulkDTO
		var bm issue.BulkInput
		if err := json.Unmarshal([]byte(body), &b); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if err := json.Unmarshal([]byte(body), &bm); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		b.IDs, bm.IDs = []int64{1, 2}, []int64{1, 2}
		if !reflect.DeepEqual(b.model(), bm) {
			t.Errorf("пакет %s: DTO %+v, модель %+v", body, b.model(), bm)
		}
	}
	var bad TaskBulkDTO
	if err := json.Unmarshal([]byte(`{"parent":{}}`), &bad); err == nil {
		t.Error("parent объектом должен отказывать, как у модели")
	}
}
