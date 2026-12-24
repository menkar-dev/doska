package web

import (
	"context"
	"sync"
	"time"
)

// Limiter считает неудачные попытки: ведро жетонов на ключ (адрес, логин), жетоны возвращаются по одному в
// refill. Верные учётные данные жетонов не тратят и пустым ведром не отклоняются; для пароля пустое ведро —
// это очередь (Slow): по одной проверке за паузу, чтобы подбор оставался медленным.
type Limiter struct {
	mu     sync.Mutex
	burst  float64
	refill time.Duration
	// slow и slowLogin — пауза между проверками пароля с одного адреса и под одним логином.
	slow      time.Duration
	slowLogin time.Duration
	now       func() time.Time
	keys      map[string]*bucket
	gates     map[string]*gate
}

type bucket struct {
	left float64
	at   time.Time
}

type gate struct {
	turn  chan struct{}
	users int // ждущие и проверяющийся; под Limiter.mu
	last  time.Time
}

const (
	slowDelay      = 2 * time.Second
	slowLoginDelay = 10 * time.Second
	// slowQueue — сколько попыток ждут своей очереди по одному ключу; следующая получает отказ.
	slowQueue = 8
	// maxKeys — предел записей: переполнение забывает случайные, а не растит память.
	maxKeys = 4096
)

func NewLimiter(burst int, refill time.Duration) *Limiter {
	return &Limiter{burst: float64(burst), refill: refill, slow: slowDelay, slowLogin: slowLoginDelay, now: time.Now,
		keys: map[string]*bucket{}, gates: map[string]*gate{}}
}

func (l *Limiter) get(key string) *bucket {
	now := l.now()
	b := l.keys[key]
	if b == nil {
		if len(l.keys) >= maxKeys { // уборка: полные вёдра ничего не помнят
			for k, v := range l.keys {
				if v.left+float64(now.Sub(v.at))/float64(l.refill) >= l.burst {
					delete(l.keys, k)
				}
			}
			// Затем те, где ещё есть жетоны, и только потом любые: пустые вёдра помнятся дольше.
			for _, floor := range []float64{1, 0} {
				for k, v := range l.keys {
					if len(l.keys) < maxKeys*3/4 {
						break
					}
					if v.left >= floor {
						delete(l.keys, k)
					}
				}
			}
		}
		b = &bucket{left: l.burst, at: now}
		l.keys[key] = b
	}
	b.left = min(l.burst, b.left+float64(now.Sub(b.at))/float64(l.refill))
	b.at = now
	return b
}

// Acquire списывает жетон сразу и атомарно: параллельная пачка попыток не проходит мимо burst.
// Успешная проверка возвращает жетон (Refund).
func (l *Limiter) Acquire(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(key)
	if b.left < 1 {
		return false
	}
	b.left--
	return true
}

func (l *Limiter) Refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(key)
	b.left = min(l.burst, b.left+1)
}

// Slow пропускает по одной попытке на ключ, не чаще раза в every. false — очередь полна или клиент ушёл;
// иначе после проверки надо вызвать done.
func (l *Limiter) Slow(ctx context.Context, key string, every time.Duration) (done func(), ok bool) {
	l.mu.Lock()
	g := l.gates[key]
	if g == nil {
		if len(l.gates) >= maxKeys {
			for k, v := range l.gates {
				if v.users == 0 {
					delete(l.gates, k)
				}
			}
		}
		g = &gate{turn: make(chan struct{}, 1)}
		l.gates[key] = g
	}
	if g.users >= slowQueue {
		l.mu.Unlock()
		return nil, false
	}
	g.users++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		g.users--
		l.mu.Unlock()
	}
	select {
	case g.turn <- struct{}{}:
	case <-ctx.Done():
		leave()
		return nil, false
	}
	done = func() {
		g.last = l.now()
		<-g.turn
		leave()
	}
	select {
	case <-time.After(g.last.Add(every).Sub(l.now())):
		return done, true
	case <-ctx.Done():
		<-g.turn
		leave()
		return nil, false
	}
}
