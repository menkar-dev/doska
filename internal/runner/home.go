// Package runner — программа на компьютере человека: берёт с доски запуски и поднимает агентов (docs/agent-launch.md).
package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

// HomeEnv — своя папка программы вместо обычной: вторая копия, проверка.
const HomeEnv = "DOSKA_RUNNER_HOME"

// Home — папка программы: настройки, состояние запусков, журнал и рабочие копии.
type Home struct {
	Dir     string
	wait    time.Duration // сколько ждать хранилище секретов: у человека оно может спросить пароль
	private bool          // задана HomeEnv: и запись секрета у неё своя
}

func OpenHome() (Home, error) {
	h := Home{Dir: os.Getenv(HomeEnv), private: true}
	if h.Dir == "" {
		// В Windows папка не переезжает с профилем: рабочие копии занимают гигабайты.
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

// mcp — подключение агентов к доске в виде, который читает Claude Code.
func (h Home) mcp() string { return filepath.ToSlash(h.path("mcp.json")) }

func (h Home) status() string { return h.path("status.json") }

// login — где лежит секрет; сам секрет сюда не пишется.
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

// Credential — адрес доски и токен программы. Они лежат одной записью: правкой файла настроек токен не увести на
// другой адрес.
type Credential struct {
	Board string `json:"board"`
	Token string `json:"token"`
}

// String не даёт токену попасть в вывод через %v.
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

// saveCredential кладёт секрет в хранилище системы, а где его нет или просили файл — в файл владельца.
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

// saveAgentToken — подключение, с которым агенты ходят на доску: их токен, а не токен программы.
func (h Home) saveAgentToken(board, token string) error {
	return writeJSON(h.mcp(), mcpFile{map[string]mcpServer{"doska": {Type: "http", URL: board + "/mcp",
		Headers: map[string]string{"Authorization": "Bearer " + token}}}})
}

// agentToken — токен агентов и адрес, для которого он сохранён; пусто — его не сохраняли.
func (h Home) agentToken() (token, url string, err error) {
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
	return strings.TrimPrefix(s.Headers["Authorization"], "Bearer "), s.URL, nil
}

func (h Home) forget() error {
	err := h.secrets(sys.StoreFile).Delete()
	if merr := os.Remove(h.mcp()); merr != nil && !errors.Is(merr, fs.ErrNotExist) {
		err = errors.Join(err, merr)
	}
	if _, kind, _ := h.credential(); kind == sys.StoreSystem {
		err = errors.Join(err, h.secrets(kind).Delete())
	}
	if rerr := os.Remove(h.path("login.json")); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		err = errors.Join(err, rerr)
	}
	return err
}

// writeJSON заменяет файл целиком и доводит его до диска.
func writeJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return sys.WritePrivate(name, append(b, '\n'))
}

// loopbackHost — имя или адрес этого компьютера.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// BoardURL — адрес доски без хвостов. По http — только этот компьютер: иначе токен уйдёт открытым.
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
