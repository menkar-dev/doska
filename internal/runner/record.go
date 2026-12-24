package runner

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

// Стадии записи о запуске.
const (
	phaseClaiming = "claiming" // ключ придуман, ответа доски ещё нет
	phaseHeld     = "held"     // запуск наш
	phaseEnded    = "ended"    // агента нет, доска об итоге ещё не знает
)

// record — запуск на диске. Пишется раньше каждого шага, после которого потеря памяти означала бы потерянный запуск
// или лишний процесс.
type record struct {
	ID       int64     `json:"id"`
	Owner    string    `json:"owner"` // отпечаток токена: запись другой доски к этой не относится
	Issue    string    `json:"issue"`
	Project  string    `json:"project"`
	Agent    string    `json:"agent,omitempty"`
	Role     string    `json:"role,omitempty"`
	Title    string    `json:"title,omitempty"` // для сообщения коммита
	Claim    string    `json:"claim"`
	Mark     string    `json:"mark"`
	Phase    string    `json:"phase"`
	Proc     sys.Proc  `json:"proc"`
	Worktree worktree  `json:"worktree"`
	Outcome  string    `json:"outcome,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Started  time.Time `json:"started,omitzero"`
}

func randomKey() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func fingerprint(token string) string {
	sum := sha256.Sum256([]byte("doska-runner " + token))
	return hex.EncodeToString(sum[:8])
}

func (h Home) recordFile(id int64) string {
	return filepath.Join(h.runs(), strconv.FormatInt(id, 10)+".json")
}

func (h Home) save(r *record) error { return writeJSON(h.recordFile(r.ID), r) }

func (h Home) drop(id int64) error {
	err := os.Remove(h.recordFile(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// records — записи прежней программы; нечитаемую откладывает в сторону.
func (h Home) records() ([]*record, error) {
	names, err := os.ReadDir(h.runs())
	if err != nil {
		return nil, err
	}
	var out []*record
	for _, n := range names {
		if !strings.HasSuffix(n.Name(), ".json") {
			continue
		}
		name := filepath.Join(h.runs(), n.Name())
		b, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		r := &record{}
		if json.Unmarshal(b, r) != nil || r.ID == 0 || r.Claim == "" {
			os.Rename(name, name+".bad")
			continue
		}
		out = append(out, r)
	}
	return out, nil
}
