package runner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

func (h Home) bridgeKeyFile() string { return h.path("bridge.key") }

func (h Home) launchConfig(id int64) string {
	return filepath.ToSlash(filepath.Join(h.path("launch"), strconv.FormatInt(id, 10)+".json"))
}

// The secret of the ordinary sessions on this computer; it stays between restarts of the program.
func (h Home) bridgeKey() (string, error) {
	b, err := sys.ReadPrivate(h.bridgeKeyFile())
	if err == nil {
		if k := strings.TrimSpace(string(b)); len(k) >= 32 {
			return k, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	k := randomKey()
	return k, sys.WritePrivate(h.bridgeKeyFile(), []byte(k+"\n"))
}

func (e *engine) openBridge(ctx context.Context) {
	addr := e.listenAddr
	if addr == "" {
		port := defaultBridgePort
		if set, err := e.home.loadSettings(); err == nil && set.BridgePort != 0 {
			port = set.BridgePort
		}
		addr = "127.0.0.1:" + strconv.Itoa(port)
	}
	// left by a program that was killed; their secrets open nothing now
	os.RemoveAll(e.home.path("launch"))
	key, err := e.home.bridgeKey()
	if err == nil {
		var b *bridge
		// the previous instance of the program may still hold the port while it exits
		for until := time.Now().Add(e.listenWait); ; {
			b, err = listenBridge(addr, e.board.Load, e.log)
			if err == nil || !time.Now().Before(until) || ctx.Err() != nil {
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(200 * time.Millisecond):
			}
		}
		if err == nil {
			b.add(key, e.sessionToken)
			e.bridge = b
			e.showStatus(func(s *Status) { s.Bridge = b.url() })
			e.log.Printf("bridge: %s", b.url())
			return
		}
	}
	e.log.Printf("bridge: not started (set another bridge_port in the settings and restart): %v", err)
}

func (e *engine) sessionToken(context.Context, string) (string, error) {
	if t := e.board.Load().agent; t != "" {
		return t, nil
	}
	return "", errors.New("the program has no token of the agents: run doska-runner login")
}

// The token of one launch: asked from the board when needed and again if the board stops taking it.
type launchToken struct {
	e     *engine
	id    int64
	claim string

	mu  sync.Mutex
	val string
}

func (t *launchToken) get(ctx context.Context, stale string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.val != "" && t.val != stale {
		return t.val, nil
	}
	out, err := t.e.board.Load().launchToken(ctx, t.id, t.claim)
	if err != nil {
		return "", err
	}
	t.val = out.Token
	return t.val, nil
}

func usesBoard(h Home, argv []string) bool {
	return slices.ContainsFunc(argv, func(a string) bool {
		return strings.Contains(a, h.mcp()) || strings.Contains(a, filepath.FromSlash(h.mcp()))
	})
}

// connect gives a launch its own way through the bridge: a token of the board held here, and a local secret
// in a file the command is pointed at. undo shuts that way.
func (e *engine) connect(ctx context.Context, rec *record) (path string, undo func(), err error) {
	if e.bridge == nil {
		return "", nil, &say{"the local port of the bridge is taken on the computer: set another bridge_port in the settings of doska-runner and restart it", errors.New("no bridge")}
	}
	t := &launchToken{e: e, id: rec.ID, claim: rec.Claim}
	out, err := e.board.Load().launchToken(ctx, rec.ID, rec.Claim)
	if err != nil {
		public := "the board gave no token for the launch: update the board or see the log on the computer"
		var no *mistake
		if r, ok := refused(err); ok {
			public = "the board gave no token for the launch: " + r.Text
		} else if errors.As(err, &no) {
			public = "the board gave no token for the launch: " + no.text
		}
		return "", nil, &say{public, err}
	}
	t.val, rec.Title = out.Token, strings.Join(strings.Fields(oneLine(out.Title)), " ")
	secret := randomKey()
	path = e.home.launchConfig(rec.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", nil, err
	}
	if err := writeJSON(path, bridgeConfig(e.bridge.url(), secret)); err != nil {
		return "", nil, err
	}
	remove := e.bridge.add(secret, t.get)
	return path, func() {
		remove()
		os.Remove(path)
	}, nil
}

func bridgeConfig(url, secret string) mcpFile {
	return mcpFile{map[string]mcpServer{"doska": {Type: "http", URL: url, Headers: map[string]string{"Authorization": "Bearer " + secret}}}}
}

// A proxy of the environment must not carry the local secret away.
func noProxyLocal(env []string) []string {
	const local = "127.0.0.1,localhost"
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		v := local
		env = slices.DeleteFunc(env, func(kv string) bool {
			k, old, _ := strings.Cut(kv, "=")
			if k != name && !(os.PathSeparator == '\\' && strings.EqualFold(k, name)) {
				return false
			}
			if old != "" {
				v = old + "," + local
			}
			return true
		})
		env = append(env, name+"="+v)
		if os.PathSeparator == '\\' {
			break
		}
	}
	return env
}
