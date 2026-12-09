package ratelimit

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// gcraScript atomically applies GCRA. Times are in microseconds.
// KEYS[1]=key ARGV[1]=interval ARGV[2]=burst
var gcraScript = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000000 + tonumber(t[2])
local interval = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local tat = tonumber(redis.call('GET', KEYS[1]) or '0')
if tat < now then tat = now end
local new_tat = tat + interval
local allow_at = new_tat - burst * interval
if now < allow_at then
  return {0, allow_at - now}
end
local ttl = math.ceil((new_tat - now) / 1000)
redis.call('SET', KEYS[1], new_tat, 'PX', math.max(ttl, 1))
return {1, 0}
`)

// Redis is a distributed limiter shared by all API replicas.
type Redis struct {
	client redis.UniversalClient
	prefix string
}

// NewRedis creates a Redis-backed limiter.
func NewRedis(client redis.UniversalClient) *Redis {
	return &Redis{client: client, prefix: "patrik:rl:"}
}

// Allow implements Limiter.
func (r *Redis) Allow(ctx context.Context, key string, l Limit) (Result, error) {
	interval := l.interval().Microseconds()
	res, err := gcraScript.Run(ctx, r.client, []string{r.prefix + key}, interval, l.burst()).Int64Slice()
	if err != nil {
		return Result{}, err
	}
	if res[0] == 1 {
		return Result{Allowed: true}, nil
	}
	return Result{Allowed: false, RetryAfter: time.Duration(res[1]) * time.Microsecond}, nil
}
