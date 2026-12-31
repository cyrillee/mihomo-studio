package ratelimit

import (
	"math"
	"sync"
	"time"
)

const (
	maxKeys              = 50_000
	defaultSweepCooldown = 5 * time.Second
)

// Limiter implements a bounded in-memory token bucket keyed by client IP.
type Limiter struct {
	mu            sync.Mutex
	buckets       map[string]*bucket
	rate          float64
	burst         float64
	idle          time.Duration
	sweepCooldown time.Duration
	lastSweep     time.Time
	sweepCount    uint64
	now           func() time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func New(limit int, window time.Duration) *Limiter {
	if limit < 1 {
		limit = 1
	}
	if window <= 0 {
		window = time.Minute
	}
	cooldown := defaultSweepCooldown
	if window < cooldown {
		cooldown = window
	}
	return &Limiter{
		buckets:       make(map[string]*bucket),
		rate:          float64(limit) / window.Seconds(),
		burst:         float64(limit),
		idle:          window,
		sweepCooldown: cooldown,
		now:           time.Now,
	}
}

func (l *Limiter) Allow(key string) (bool, time.Duration) {
	if key == "" {
		return true, 0
	}
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastSweep) >= l.idle {
		l.sweepIdleLocked(now)
	}

	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxKeys && now.Sub(l.lastSweep) >= l.sweepCooldown {
			l.sweepIdleLocked(now)
		}
		if len(l.buckets) >= maxKeys {
			// Table is still saturated with active keys: fail closed in O(1) for unseen
			// keys instead of rescanning all 50k buckets on every request or wiping the map.
			return false, l.idle
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	} else {
		b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
		b.last = now
	}

	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}

	wait := time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	return false, wait.Round(time.Second) + time.Second
}

func (l *Limiter) sweepIdleLocked(now time.Time) {
	l.lastSweep = now
	l.sweepCount++
	for key, b := range l.buckets {
		if now.Sub(b.last) >= l.idle {
			delete(l.buckets, key)
		}
	}
}
