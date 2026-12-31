package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// One run at a time for a person, even after its time is over; others are not held up until all places are taken.
func TestBenchKeepsAHangingRunAlone(t *testing.T) {
	b, release := &bench{}, make(chan struct{})
	hang := func(context.Context) int { <-release; return 1 }
	quick := func(context.Context) int { return 2 }
	if _, err := onBench(b, "ann", -time.Second+10*time.Millisecond, hang); err == nil {
		t.Fatal("a run without an end has ended")
	}
	if _, err := onBench(b, "ann", time.Second, quick); err == nil {
		t.Error("a second run next to the hanging one")
	}
	if v, err := onBench(b, "bob", time.Second, quick); v != 2 || err != nil {
		t.Errorf("another person: %d, %v", v, err)
	}
	if _, err := onBench(b, "bob", -time.Second+10*time.Millisecond, hang); err == nil {
		t.Fatal("a run without an end has ended")
	}
	if _, err := onBench(b, "cid", time.Second, quick); err == nil {
		t.Error("no limit for everybody together")
	}
	close(release)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if v, _ := onBench(b, "ann", time.Second, quick); v == 2 {
			return
		}
	}
	t.Error("the place is not given back")
}

func TestBenchOutlivesAPanic(t *testing.T) {
	b := &bench{}
	for range benchMax + 1 {
		if _, err := onBench(b, "ann", time.Second, func(context.Context) int { panic("x") }); !errors.Is(err, i18n.ErrInvalid) {
			t.Fatalf("a panic: %v", err)
		}
		for held := true; held; {
			b.mu.Lock()
			held = b.busy["ann"]
			b.mu.Unlock()
		}
	}
}
