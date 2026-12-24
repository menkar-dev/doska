package service

import (
	"sync"
	"time"
)

const (
	// maxRunnerStreams — потоков на одну программу. Лишним считается старейший: после смены сети прежние соединения
	// ещё числятся живыми, а новое отказа получить не должно.
	maxRunnerStreams = 4
	// runnerSilence — программа читает запуски не реже раза в минуту; молчит дольше — её поток мёртв, хотя TCP ещё не знает.
	runnerSilence = 90 * time.Second
)

// runHub будит подключённые программы запуска. Состояние запусков — в базе: пропавший сигнал ничего не теряет.
type runHub struct {
	mu   sync.Mutex
	subs map[int64][]*RunnerStream // старые первыми
	last map[int64]time.Time       // последний запрос программы
	shut bool
}

// RunnerStream — подключение программы: Wake — пора перечитать запуски, Done — поток пора закрыть.
type RunnerStream struct {
	Wake   chan struct{}
	Done   chan struct{}
	hub    *runHub
	runner int64
}

func newRunHub() *runHub {
	return &runHub{subs: map[int64][]*RunnerStream{}, last: map[int64]time.Time{}}
}

func (h *runHub) subscribe(runner int64) *RunnerStream {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := &RunnerStream{Wake: make(chan struct{}, 1), Done: make(chan struct{}), hub: h, runner: runner}
	if h.shut {
		close(s.Done)
		return s
	}
	if old := h.subs[runner]; len(old) >= maxRunnerStreams {
		h.drop(old[0])
	}
	h.subs[runner] = append(h.subs[runner], s)
	return s
}

// drop закрывает поток, если он ещё числится; h.mu держит вызывающий.
func (h *runHub) drop(s *RunnerStream) {
	for i, x := range h.subs[s.runner] {
		if x == s {
			h.subs[s.runner] = append(h.subs[s.runner][:i:i], h.subs[s.runner][i+1:]...)
			close(s.Done)
		}
	}
	if len(h.subs[s.runner]) == 0 {
		delete(h.subs, s.runner)
	}
}

func (s *RunnerStream) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.drop(s)
}

func (h *runHub) wake() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, streams := range h.subs {
		for _, s := range streams {
			select {
			case s.Wake <- struct{}{}:
			default: // непрочитанный сигнал уже ждёт
			}
		}
	}
}

func (h *runHub) heard(runner int64, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last[runner] = now
}

func (h *runHub) connected(runner int64, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs[runner]) > 0 && now.Sub(h.last[runner]) < runnerSilence
}

func (h *runHub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.shut = true
	for _, streams := range h.subs {
		for _, s := range append([]*RunnerStream(nil), streams...) {
			h.drop(s)
		}
	}
}
