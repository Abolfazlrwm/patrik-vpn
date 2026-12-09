// Package broker fans out "node peer set changed" notifications so that node
// agents blocked in a long-poll wake up immediately. The in-memory broker is
// sufficient for a single API replica; the Redis broker spans replicas.
package broker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Broker publishes and subscribes to per-node change signals.
type Broker interface {
	Publish(ctx context.Context, nodeIDs ...uuid.UUID)
	// Subscribe returns a channel that receives a value after any Publish for
	// nodeID. The cancel function must be called to release resources.
	Subscribe(nodeID uuid.UUID) (<-chan struct{}, func())
}

// Memory is a process-local broker.
type Memory struct {
	mu   sync.Mutex
	subs map[uuid.UUID]map[chan struct{}]struct{}
}

// NewMemory creates an in-memory broker.
func NewMemory() *Memory { return &Memory{subs: map[uuid.UUID]map[chan struct{}]struct{}{}} }

// Publish implements Broker.
func (m *Memory) Publish(_ context.Context, nodeIDs ...uuid.UUID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range nodeIDs {
		for ch := range m.subs[id] {
			select {
			case ch <- struct{}{}:
			default: // already signalled
			}
		}
	}
}

// Subscribe implements Broker.
func (m *Memory) Subscribe(nodeID uuid.UUID) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	if m.subs[nodeID] == nil {
		m.subs[nodeID] = map[chan struct{}]struct{}{}
	}
	m.subs[nodeID][ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.subs[nodeID], ch)
		if len(m.subs[nodeID]) == 0 {
			delete(m.subs, nodeID)
		}
		m.mu.Unlock()
	}
}

const redisChannel = "patrik:node-peers"

// Redis relays publications through Redis pub/sub to every replica's local
// Memory broker.
type Redis struct {
	local  *Memory
	client redis.UniversalClient
}

// NewRedis starts a subscriber goroutine that lives until ctx is cancelled.
func NewRedis(ctx context.Context, client redis.UniversalClient) *Redis {
	r := &Redis{local: NewMemory(), client: client}
	go r.run(ctx)
	return r
}

func (r *Redis) run(ctx context.Context) {
	for ctx.Err() == nil {
		sub := r.client.Subscribe(ctx, redisChannel)
		ch := sub.Channel()
		for msg := range ch {
			if id, err := uuid.Parse(msg.Payload); err == nil {
				r.local.Publish(ctx, id)
			}
		}
		_ = sub.Close()
		if ctx.Err() == nil {
			slog.Warn("broker: redis subscription ended, retrying")
			time.Sleep(time.Second)
		}
	}
}

// Publish implements Broker.
func (r *Redis) Publish(ctx context.Context, nodeIDs ...uuid.UUID) {
	for _, id := range nodeIDs {
		if err := r.client.Publish(ctx, redisChannel, id.String()).Err(); err != nil {
			slog.ErrorContext(ctx, "broker: publish failed; delivering locally", "err", err)
			r.local.Publish(ctx, id)
		}
	}
}

// Subscribe implements Broker.
func (r *Redis) Subscribe(nodeID uuid.UUID) (<-chan struct{}, func()) {
	return r.local.Subscribe(nodeID)
}
