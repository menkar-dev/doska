package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// длинное имя при «в новый спринт», объём закрытого, даты идущего.
func TestSprintReviewFixes(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	long := strings.Repeat("д", 60)
	sp, err := s.CreateSprint(ctx, SprintInput{Name: &long, Author: "test"})
	Must(t, err)
	done := Mk(t, s, "сделана", func(n *NewTask) { n.Project = "infra"; five := 5; n.Points = &five; n.Sprint = fmt.Sprint(sp.ID) })
	Mk(t, s, "хвост", func(n *NewTask) { n.Project = "infra"; three := 3; n.Points = &three; n.Sprint = fmt.Sprint(sp.ID) })
	_, err = s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"})
	Must(t, err)

	// Идущему спринту начало не меняют и конец не снимают; конец сдвигается.
	if _, err := s.UpdateSprint(ctx, sp.ID, SprintInput{StartDate: Ptr("2099-01-01"), Author: "test"}); err == nil {
		t.Fatal("начало идущего спринта изменилось")
	}
	if _, err := s.UpdateSprint(ctx, sp.ID, SprintInput{EndDate: Ptr(""), Author: "test"}); err == nil {
		t.Fatal("конец идущего спринта снят")
	}
	if _, err := s.UpdateSprint(ctx, sp.ID, SprintInput{EndDate: Ptr("2099-12-31"), Author: "test"}); err != nil {
		t.Fatalf("сдвиг конца идущего: %v", err)
	}

	SetStatus(t, s, done, "done")
	res, err := s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "new", Author: "test"})
	if err != nil {
		t.Fatalf("завершение в новый спринт с длинным именем: %v", err)
	}
	if n := len([]rune(res.MovedTo)); n > sprintNameMax || !strings.Contains(res.MovedTo, "(continued)") {
		t.Fatalf("имя хвоста: %q (%d)", res.MovedTo, n)
	}
	closed, err := s.Sprint(ctx, sp.ID)
	Must(t, err)
	if closed.DonePoints != 5 || closed.Points != 8 {
		t.Fatalf("закрытый: сделано %d из %d, ждали 5 из 8", closed.DonePoints, closed.Points)
	}
}
