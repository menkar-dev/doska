package luarule

import (
	"errors"
	"testing"
	"time"
)

func TestReadsOfACall(t *testing.T) {
	p, err := Compile([]File{{Name: "main.lua", Source: []byte(`doska.validate "a" { run = function(e)
  local ok = pcall(doska.issue, "A-1")
  return doska.refuse("went on")
end }`)}}, nil, testReadLimits)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(l Limits, read Reader) (Verdict, error) {
		l.Read = read
		return p.RunCheck("a", nil, nil, l)
	}
	if v, err := ask(testReadLimits, func(string, []any, time.Duration) (any, error) { return nil, errors.New("no") }); err != nil || v.Text != "went on" {
		t.Errorf("a fault of the script is caught: %v %v", v, err)
	}
	if _, err := ask(testReadLimits, func(string, []any, time.Duration) (any, error) { return nil, ErrTime }); !errors.Is(err, ErrTime) {
		t.Errorf("time: %v", err)
	}
	lost := &LostError{errors.New("gone")}
	if _, err := ask(testReadLimits, func(string, []any, time.Duration) (any, error) { return nil, lost }); err != error(lost) {
		t.Errorf("lost: %v", err)
	}
	// the caller answers itself, so nothing reads after the call is over
	l := testReadLimits
	l.Time = 20 * time.Millisecond
	over := false
	_, err = ask(l, func(_ string, _ []any, left time.Duration) (any, error) {
		if over || left > l.Time {
			t.Errorf("over %v, left %v", over, left)
		}
		time.Sleep(60 * time.Millisecond)
		return nil, nil
	})
	if over = true; !errors.Is(err, ErrTime) {
		t.Errorf("a slow read: %v", err)
	}
}

var testReadLimits = Limits{Time: time.Second, Memory: 16 << 20}
