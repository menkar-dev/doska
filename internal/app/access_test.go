//go:build !ui

package app

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/web"
)

func TestIssueSecretMustStandAlone(t *testing.T) {
	const good = "invented-issuing-secret-0123456789abcdef"
	if v, err := issueSecret("  ", good, good); v != "" || err != nil {
		t.Fatalf("unset: %q %v", v, err)
	}
	if v, err := issueSecret(good, "another", "third"); v != good || err != nil {
		t.Fatalf("good: %v", err)
	}
	for name, c := range map[string][3]string{
		"short": {"short-invented", "", ""}, "as shared token": {good, good, ""}, "as health secret": {good, "", good},
	} {
		_, err := issueSecret(c[0], c[1], c[2])
		if err == nil || strings.Contains(err.Error(), c[0]) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAgentTokenTTLBounds(t *testing.T) {
	for v, want := range map[string]time.Duration{"": time.Hour, "5": 5 * time.Minute, "1440": 24 * time.Hour, "4": 0, "1441": 0, "1h": 0} {
		got, err := agentTokenTTL(v)
		if got != want || (err == nil) != (want > 0) {
			t.Errorf("%q: %v %v", v, got, err)
		}
	}
}

func TestMaxColumnsBounds(t *testing.T) {
	for v, want := range map[string]int{"": 8, "5": 5, "30": 30, "4": 0, "31": 0, "many": 0} {
		if got, err := maxColumns(v); got != want || (err == nil) != (want > 0) {
			t.Errorf("%q: %v %v", v, got, err)
		}
	}
}

func TestSharedModeByDatabase(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenMem(t, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for v, want := range map[string]web.SharedTokenMode{"": web.SharedOff, "on": web.SharedOn, "warn": web.SharedWarn} {
		if got, err := sharedMode(ctx, st, v, false); got != want || err != nil {
			t.Errorf("new board, %q: %q %v", v, got, err)
		}
	}
	// what the migration leaves in a board that existed before
	if _, err := st.DB.Exec(`UPDATE fields SET config = '"warn"' WHERE key = 'shared_default'`); err != nil {
		t.Fatal(err)
	}
	if got, err := sharedMode(ctx, st, "", false); got != web.SharedWarn || err != nil {
		t.Errorf("existing board: %q %v", got, err)
	}
	for v, want := range map[string]web.SharedTokenMode{"": web.SharedOff, "warn": web.SharedWarn} {
		if got, err := sharedMode(ctx, st, v, true); got != want || err != nil {
			t.Errorf("existing board reachable from outside, %q: %q %v", v, got, err)
		}
	}
}

func TestSessionKeyIsKept(t *testing.T) {
	db := filepath.Join(t.TempDir(), "board.db")
	key, created, err := sessionKey(db)
	if err != nil || !created || len(key) < 32 {
		t.Fatalf("first start: %d %v %v", len(key), created, err)
	}
	again, created, err := sessionKey(db)
	if err != nil || created || !bytes.Equal(key, again) {
		t.Fatalf("second start: %v %v", created, err)
	}
}
