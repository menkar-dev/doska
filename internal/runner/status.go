package runner

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Status — status.json: что работающая программа рассказывает команде status.
type Status struct {
	PID       int           `json:"pid"`
	Started   time.Time     `json:"started"`
	Board     string        `json:"board"`
	Connected bool          `json:"connected"`
	Since     time.Time     `json:"since,omitzero"`
	Error     string        `json:"error,omitempty"`
	Agents    []AgentStatus `json:"agents"`
}

type AgentStatus struct {
	Issue string `json:"issue"`
	Phase string `json:"phase"`
}

// showStatus меняет состояние и кладёт его на диск.
func (e *engine) showStatus(change func(*Status)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	change(&e.state)
	e.state.Agents = nil
	for _, j := range e.jobs {
		a := AgentStatus{Issue: j.rec.Issue, Phase: "preparing"}
		if j.running.Load() {
			a.Phase = "working"
		}
		if !j.active {
			a.Phase = "reporting"
		}
		e.state.Agents = append(e.state.Agents, a)
	}
	slices.SortFunc(e.state.Agents, func(a, b AgentStatus) int { return strings.Compare(a.Issue, b.Issue) })
	if err := writeJSON(e.home.status(), e.state); err != nil {
		e.log.Print(err)
	}
}

func (h Home) readStatus() (Status, error) {
	var s Status
	b, err := os.ReadFile(h.status())
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	return s, err
}

const (
	logSize  = 2 << 20
	logFiles = 3
)

// rotating — журнал программы: полный файл переименовывается в .1, .1 — в .2, старший удаляется.
type rotating struct {
	mu   sync.Mutex
	name string
	max  int64
	f    *os.File
	size int64
}

func openLog(name string) (*rotating, error) {
	r := &rotating{name: name, max: logSize}
	return r, r.open()
}

func (r *rotating) open() error {
	f, err := os.OpenFile(r.name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.size = f, fi.Size()
	return nil
}

func (r *rotating) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f != nil && r.size > 0 && r.size+int64(len(b)) > r.max {
		r.f.Close()
		r.f = nil
		for i := logFiles - 1; i > 0; i-- {
			from := r.name
			if i > 1 {
				from += "." + strconv.Itoa(i-1)
			}
			os.Rename(from, r.name+"."+strconv.Itoa(i))
		}
	}
	if r.f == nil {
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(b)
	r.size += int64(n)
	return n, err
}

func (r *rotating) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	return r.f.Close()
}

// hiding вырезает токен из всего, что уходит в журнал: последний рубеж, в сообщения он и так не попадает.
type hiding struct {
	w     io.Writer
	token func() string
}

func (h hiding) Write(b []byte) (int, error) {
	if t := h.token(); t != "" {
		if s := strings.ReplaceAll(string(b), t, "***"); len(s) != len(b) {
			_, err := io.WriteString(h.w, s)
			return len(b), err
		}
	}
	return h.w.Write(b)
}

// pruneLogs удаляет старые журналы агентов.
func (h Home) pruneLogs(now time.Time) {
	names, _ := filepath.Glob(filepath.Join(h.logs(), "*-*.log"))
	for _, n := range names {
		if fi, err := os.Stat(n); err == nil && now.Sub(fi.ModTime()) > keepLogs {
			os.Remove(n)
		}
	}
}
