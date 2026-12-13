package ratelimit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type entry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// KeyedLimiter provides thread-safe per-key token bucket rate limiting with idle eviction.
type KeyedLimiter struct {
	mu      sync.Mutex
	limit   rate.Limit
	burst   int
	ttl     time.Duration
	entries map[string]*entry
	nowFunc func() time.Time
}

// NewKeyedLimiter creates a limiter allowing `limit` requests per second with `burst` capacity.
func NewKeyedLimiter(limit rate.Limit, burst int, idleTTL time.Duration) *KeyedLimiter {
	if idleTTL <= 0 {
		idleTTL = 10 * time.Minute
	}
	return &KeyedLimiter{
		limit:   limit,
		burst:   burst,
		ttl:     idleTTL,
		entries: make(map[string]*entry),
		nowFunc: time.Now,
	}
}

// Allow reports whether a request for `key` may proceed immediately.
func (k *KeyedLimiter) Allow(key string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()

	now := k.nowFunc()
	if len(k.entries) > 2048 {
		for existingKey, e := range k.entries {
			if now.Sub(e.lastSeen) > k.ttl {
				delete(k.entries, existingKey)
			}
		}
	}

	e, ok := k.entries[key]
	if !ok {
		e = &entry{
			limiter: rate.NewLimiter(k.limit, k.burst),
		}
		k.entries[key] = e
	}
	e.lastSeen = now
	return e.limiter.AllowN(now, 1)
}
