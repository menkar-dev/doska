package service

import (
	"context"
	"testing"
	"time"
)

// One run at a time for a person, even after its time is over; others are not held up until all places are taken.
func TestBenchKeepsAHangingRunAlone(t *testing.T) {
	b, release := &bench{}, make(chan struct{})
	hang := func(context.Context) int { <-release; return 1 }
	quick := func(context.Context) int { return 2 }
	for _, who := range []string{"ann", "bob", "cid"} {
		if _, err := onBench(b, who, -time.Second+10*time.Millisecond, hang); err == nil {
			t.Fatalf("%s: a run without an end has ended", who)
		}
	}
	if _, err := onBench(b, "ann", time.Second, quick); err == nil {
		t.Error("a second run next to the hanging one")
	}
	if v, err := onBench(b, "dan", time.Second, quick); v != 2 || err != nil {
		t.Errorf("another person: %d, %v", v, err)
	}
	go onBench(b, "eve", time.Second, hang)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if _, err := onBench(b, "fay", time.Second, quick); err != nil {
			close(release)
			for ; time.Now().Before(end); time.Sleep(time.Millisecond) {
				if v, _ := onBench(b, "ann", time.Second, quick); v == 2 {
					return
				}
			}
			t.Fatal("the place is not given back")
		}
	}
	t.Error("no limit for everybody together")
}
