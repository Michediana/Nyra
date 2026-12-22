package api

import (
	"sync"
	"time"
)

// rateLimiter conta le richieste per client in finestre di un minuto.
type rateLimiter struct {
	max    int
	mu     sync.Mutex
	window time.Time
	counts map[string]int
}

func newRateLimiter(max int) *rateLimiter {
	return &rateLimiter{max: max, counts: map[string]int{}}
}

func (l *rateLimiter) allow(client string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.Sub(l.window) >= time.Minute {
		l.window = now
		l.counts = map[string]int{} // la mappa non cresce all'infinito
	}
	l.counts[client]++
	return l.counts[client] <= l.max
}
