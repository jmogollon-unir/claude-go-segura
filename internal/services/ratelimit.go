package services

import (
	"sync"
	"time"
)

// pruneThreshold es el tamaño a partir del cual se purgan entradas caducadas.
const pruneThreshold = 10_000

type window struct {
	count int
	reset time.Time
}

// limiter es un limitador de ventana fija en memoria.
type limiter struct {
	mu      sync.Mutex
	period  time.Duration
	now     func() time.Time
	entries map[string]*window
}

func newLimiter(period time.Duration, now func() time.Time) *limiter {
	return &limiter{period: period, now: now, entries: map[string]*window{}}
}

// take reserva un intento. La reserva se hace antes de verificar la credencial
// para que las peticiones concurrentes no puedan saltarse el límite.
func (l *limiter) take(key string, limit int) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if len(l.entries) >= pruneThreshold {
		for k, w := range l.entries {
			if !now.Before(w.reset) {
				delete(l.entries, k)
			}
		}
	}
	w := l.entries[key]
	if w == nil || !now.Before(w.reset) {
		w = &window{reset: now.Add(l.period)}
		l.entries[key] = w
	}
	if w.count >= limit {
		return &RateLimitError{RetryAfter: w.reset.Sub(now)}
	}
	w.count++
	return nil
}

// release devuelve un intento reservado que resultó legítimo.
func (l *limiter) release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.entries[key]; w != nil && w.count > 0 {
		w.count--
	}
}

// clear borra el historial de una clave.
func (l *limiter) clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}
