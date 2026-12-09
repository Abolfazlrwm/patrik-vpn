// Package ratelimit implements the Generic Cell Rate Algorithm (GCRA) with an
// in-memory backend (single replica) and a Redis backend (multi replica).
package ratelimit

import (
	"context"
	"sync"
	"time"
)

// Limit allows Rate events per Period with bursts of up to Burst events.
type Limit struct {
	Rate   int
	Period time.Duration
	Burst  int
}

func (l Limit) interval() time.Duration { return l.Period / time.Duration(max(l.Rate, 1)) }

func (l Limit) burst() int { return max(l.Burst, 1) }

// Result describes a rate-limit decision.
type Result struct {
	Allowed    bool
	RetryAfter time.Duration
}

// Limiter decides whether an event identified by key may proceed.
type Limiter interface {
	Allow(ctx context.Context, key string, l Limit) (Result, error)
}

// gcra computes the next theoretical arrival time.
func gcra(now, tat time.Time, l Limit) (newTAT time.Time, res Result) {
	if tat.Before(now) {
		tat = now
	}
	interval := l.interval()
	newTAT = tat.Add(interval)
	allowAt := newTAT.Add(-time.Duration(l.burst()) * interval)
	if now.Before(allowAt) {
		return tat, Result{Allowed: false, RetryAfter: allowAt.Sub(now)}
	}
	return newTAT, Result{Allowed: true}
}

// Memory is a process-local limiter.
type Memory struct {
	mu      sync.Mutex
	tats    map[string]time.Time
	now     func() time.Time
	lastGC  time.Time
	maxKeys int
}

// NewMemory returns an in-memory limiter.
func NewMemory() *Memory {
	return &Memory{tats: map[string]time.Time{}, now: time.Now, maxKeys: 200_000}
}

// Allow implements Limiter.
func (m *Memory) Allow(_ context.Context, key string, l Limit) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if now.Sub(m.lastGC) > time.Minute || len(m.tats) > m.maxKeys {
		for k, t := range m.tats {
			if t.Before(now) {
				delete(m.tats, k)
			}
		}
		m.lastGC = now
	}
	newTAT, res := gcra(now, m.tats[key], l)
	if res.Allowed {
		m.tats[key] = newTAT
	}
	return res, nil
}
