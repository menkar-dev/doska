package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

const HomeEnv = "DOSKA_RUNNER_HOME"

type Home struct {
	Dir     string
	wait    time.Duration
	private bool
}

func OpenHome() (Home, error) {
	h := Home{Dir: os.Getenv(HomeEnv), private: true}
	if h.Dir == "" {
		dir := os.UserConfigDir
		if runtime.GOOS == "windows" {
			dir = os.UserCacheDir
		}
		base, err := dir()
		if err != nil {
			return h, err
		}
		h = Home{Dir: filepath.Join(base, "doska-runner")}
	}
	var err error
	if h.Dir, err = filepath.Abs(h.Dir); err != nil {
		return h, err
	}
	for _, d := range []string{h.Dir, h.runs(), h.logs()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return h, err
		}
	}
	return h, nil
}

func (h Home) path(name string) string { return filepath.Join(h.Dir, name) }
func (h Home) runs() string            { return h.path("runs") }
func (h Home) logs() string            { return h.path("logs") }
func (h Home) settings() string        { return h.path("settings.json") }
func (h Home) stopFile() string        { return h.path("stop") }

func (h Home) mcp() string { return filepath.ToSlash(h.path("mcp.json")) }

func (h Home) status() string { return h.path("status.json") }

type login struct {
	Store string `json:"store"`
}

func (h Home) secrets(kind string) sys.Secrets {
	target := "doska-runner"
	if h.private {
		sum := sha256.Sum256([]byte(h.Dir))
		target += "-" + hex.EncodeToString(sum[:6])
	}
	return sys.Secrets{Kind: kind, Target: target, File: h.path("credential"), Wait: h.wait}
}

// Address and token are one record, so editing the settings file cannot send the token elsewhere.
type Credential struct {
	Board string `json:"board"`
	Token string `json:"token"`
	Agent string `json:"agent,omitempty"`
}

func (c Credential) String() string { return c.Board }

func (h Home) credential() (Credential, string, error) {
	var c Credential
	var l login
	b, err := os.ReadFile(h.path("login.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return c, "", sys.ErrNoSecret
	}
	if err == nil {
		err = json.Unmarshal(b, &l)
	}
	if err != nil {
		return c, "", fmt.Errorf("login.json: %w", err)
	}
	if b, err = h.secrets(l.Store).Load(); err != nil {
		return c, l.Store, err
	}
	if json.Unmarshal(b, &c) != nil {
		return c, l.Store, errors.New("the saved credential is damaged: run doska-runner login")
	}
	c.Board, err = BoardURL(c.Board)
	return c, l.Store, err
}

func (h Home) saveCredential(c Credential, file bool) (string, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	kind := sys.StoreSystem
	if file {
		kind = sys.StoreFile
	}
	err = h.secrets(kind).Save(b)
	if errors.Is(err, sys.ErrNoStore) {
		kind = sys.StoreFile
		err = h.secrets(kind).Save(b)
	}
	if err != nil {
		return "", err
	}
	if kind == sys.StoreSystem {
		h.secrets(sys.StoreFile).Delete()
	}
	return kind, writeJSON(h.path("login.json"), login{Store: kind})
}

type mcpServer struct {
	Type    string            `json:"type"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

type mcpFile struct {
	Servers map[string]mcpServer `json:"mcpServers"`
}

// Earlier versions kept the token of the agents in mcp.json for Claude Code to read; it moves into the
// credential of this program, which alone uses it now.
func (h Home) adoptAgentToken(l *log.Logger) error {
	old, address, err := h.legacyAgentToken()
	if err != nil || old == "" {
		return err
	}
	c, kind, err := h.credential()
	if err != nil {
		return err
	}
	if c.Agent == "" && address == c.Board+"/mcp" {
		c.Agent = old
		if _, err := h.saveCredential(c, kind == sys.StoreFile); err != nil {
			return err
		}
	} else if c.Agent == "" {
		l.Print("mcp.json of another board is deleted with its token: run doska-runner login")
	}
	return os.Remove(h.mcp())
}

func (h Home) legacyAgentToken() (token, address string, err error) {
	b, err := sys.ReadPrivate(h.mcp())
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", nil
	}
	var f mcpFile
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if err != nil {
		return "", "", fmt.Errorf("mcp.json: %w", err)
	}
	s := f.Servers["doska"]
	return bearer(s.Headers["Authorization"]), s.URL, nil
}

func (h Home) forget() error {
	err := h.secrets(sys.StoreFile).Delete()
	for _, name := range []string{h.mcp(), h.bridgeKeyFile()} {
		if merr := os.Remove(name); merr != nil && !errors.Is(merr, fs.ErrNotExist) {
			err = errors.Join(err, merr)
		}
	}
	if _, kind, _ := h.credential(); kind == sys.StoreSystem {
		err = errors.Join(err, h.secrets(kind).Delete())
	}
	if rerr := os.Remove(h.path("login.json")); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		err = errors.Join(err, rerr)
	}
	return err
}

func writeJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return sys.WritePrivate(name, append(b, '\n'))
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Plain http only to this machine, otherwise the token travels in the clear.
func BoardURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("the board address is empty")
	}
	if !strings.Contains(s, "://") {
		host := s
		if h, _, err := net.SplitHostPort(s); err == nil {
			host = h
		}
		if loopbackHost(host) {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", errors.New("the board address is not a URL: expected https://board.example.com")
	}
	switch {
	case u.User != nil:
		return "", errors.New("the board address must not contain a name or a password")
	case u.Scheme == "http" && !loopbackHost(u.Hostname()):
		return "", errors.New("plain http is allowed only for this computer (localhost); use https for a remote board")
	case u.Scheme != "http" && u.Scheme != "https":
		return "", errors.New("the board address must start with https://")
	}
	path := strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/mcp")
	return u.Scheme + "://" + u.Host + path, nil
}
