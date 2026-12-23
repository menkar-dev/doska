package demo

import (
	"testing"
	"time"
)

// Демо разворачивается на любой день установки: конец года, 29 февраля, раннее утро.
func TestBuildAnyDate(t *testing.T) {
	for _, now := range []time.Time{
		time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC),
		time.Date(2027, 1, 1, 0, 0, 30, 0, time.UTC),
		time.Date(2028, 2, 29, 12, 0, 0, 0, time.UTC),
		time.Date(2028, 3, 1, 8, 0, 0, 0, time.UTC),
		time.Now(),
	} {
		s, err := Build(now)
		if err != nil {
			t.Fatal(now, err)
		}
		if n := len(s.Tasks); n < 80 || n > 120 {
			t.Fatalf("задач %d", n)
		}
		today := now.Format("2006-01-02")
		cur := s.Sprints[len(s.Sprints)-1]
		if cur.Closed || cur.Start > today || cur.End < today {
			t.Fatalf("%s: идущий спринт %s..%s", now, cur.Start, cur.End)
		}
		for _, task := range s.Tasks {
			for i, e := range task.Entries {
				if e.At.After(now) || i > 0 && e.At.Before(task.Entries[i-1].At) {
					t.Fatalf("%s: %s: запись %d не по порядку или в будущем: %s", now, task.Ref, i, e.At)
				}
			}
			if task.Start != "" && task.Due != "" && task.Start > task.Due {
				t.Fatalf("%s: начало позже срока", task.Ref)
			}
		}
		done := map[int]int{}
		for i, sp := range s.Sprints[:len(s.Sprints)-1] {
			if !sp.Closed || sp.End >= today || len(sp.Burndown) != sprintDays {
				t.Fatalf("%s: спринт %s", now, sp.Name)
			}
			done[i+1] = sp.Scope - sp.Burndown[len(sp.Burndown)-1].Remaining
		}
		// Сюжет: перегруженный четвёртый, в третьем добавляли посреди, последний закрытый — лучший.
		four, three := s.Sprints[3], s.Sprints[2]
		if four.Committed <= four.Capacity || done[4] >= four.Committed*3/4 {
			t.Fatalf("четвёртый не перегружен: обещано %d, сделано %d", four.Committed, done[4])
		}
		if three.Scope <= three.Committed {
			t.Fatalf("в третьем ничего не добавили: %d/%d", three.Committed, three.Scope)
		}
		if done[6] <= done[1] || done[6] <= done[3] {
			t.Fatalf("скорость не растёт: %v", done)
		}
		if len(s.Flow) == 0 {
			t.Fatal("нет срезов потока")
		}
		if testing.Verbose() {
			for i, sp := range s.Sprints {
				t.Logf("S%d committed %d scope %d done %d", i+1, sp.Committed, sp.Scope, done[i+1])
			}
		}
	}
}
