package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/web"
)

const (
	issueSecretEnv  = "TASKBOARD_ISSUE_SECRET"
	agentMinutesEnv = "TASKBOARD_AGENT_TOKEN_MINUTES"
	maxColumnsEnv   = "SIMPLE_MAX_COLUMNS"
	minIssueSecret  = 32
)

// The issuing secret must not double as another one: each opens something different. Errors name variables only.
func issueSecret(v, shared, health string) (string, error) {
	if v = strings.TrimSpace(v); v == "" {
		return "", nil
	}
	if len(v) < minIssueSecret {
		return "", fmt.Errorf("%s is shorter than %d characters: generate a random one (docs/setup.md, \"Agent tokens\")", issueSecretEnv, minIssueSecret)
	}
	if v == shared || v == health {
		return "", fmt.Errorf("%s repeats TASKBOARD_TOKEN or TASKBOARD_HEALTH_SECRET: it needs a value of its own", issueSecretEnv)
	}
	return v, nil
}

func maxColumns(v string) (int, error) {
	if v == "" {
		return issue.DefaultMaxColumns, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 5 || n > 30 {
		return 0, fmt.Errorf("%s=%q: columns, 5–30", maxColumnsEnv, v)
	}
	return n, nil
}

func agentTokenTTL(v string) (time.Duration, error) {
	if v == "" {
		return time.Hour, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 5 || n > 24*60 {
		return 0, fmt.Errorf("%s=%q: minutes, 5–1440", agentMinutesEnv, v)
	}
	return time.Duration(n) * time.Minute, nil
}

// An unset mode depends on the database: an installation older than session tokens keeps the shared token, unless
// the board is reachable from outside.
func sharedMode(ctx context.Context, st *store.Store, v string, outside bool) (web.SharedTokenMode, error) {
	if strings.TrimSpace(v) == "" {
		def, err := st.SharedTokenDefault(ctx)
		if err != nil {
			return "", err
		}
		if outside && def != string(web.SharedOff) {
			log.Print("TASKBOARD_SHARED_TOKEN_MODE is not set and the board has an outside name or HTTPS_ONLY: the shared token is refused (docs/setup.md, \"Agent tokens\")")
			def = string(web.SharedOff)
		}
		v = def
	}
	return web.ParseSharedTokenMode(v)
}

// The cookie signing key lives next to the database, not in it: a copy of the database does not carry it.
func sessionKey(dbPath string) (key []byte, created bool, err error) {
	path := filepath.Join(filepath.Dir(dbPath), "session.key")
	b, err := os.ReadFile(path)
	if err == nil && len(b) >= 32 {
		return b, false, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	s := rand.Text() + rand.Text()
	if err := writeSecret(path, s); err != nil {
		return nil, false, err
	}
	return []byte(s), true, nil
}
