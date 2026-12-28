package web

import (
	"context"
	"sync"
	"time"
)

// Жетоны возвращаются по одному в refill. Верные данные жетонов не тратят; для пароля пустое ведро — очередь (Slow), чтобы подбор оставался медленным.
type Limiter struct {
	mu        sync.Mutex
	burst     float64
	refill    time.Duration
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
	users int // под Limiter.mu
	last  time.Time
}

const (
	slowDelay      = 2 * time.Second
	slowLoginDelay = 10 * time.Second
	// следующая получает отказ
	slowQueue = 8
	// переполнение забывает случайные, а не растит память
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
		if len(l.keys) >= maxKeys { // полные вёдра ничего не помнят
			for k, v := range l.keys {
				if v.left+float64(now.Sub(v.at))/float64(l.refill) >= l.burst {
					delete(l.keys, k)
				}
			}
			// пустые вёдра помнятся дольше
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

// списывает атомарно: параллельная пачка не проходит мимо burst; успех возвращает жетон (Refund)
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

// false — очередь полна или клиент ушёл; иначе после проверки вызвать done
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
