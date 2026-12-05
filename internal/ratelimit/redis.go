package ratelimit

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis runs GCRA in a Lua script (atomic per key, server clock). Works with
// Redis, Valkey and ElastiCache, including TLS (rediss://).
type Redis struct {
	C      redis.UniversalClient
	Prefix string
}

// redisTimeout bounds every Redis call, dial and retries included, so a Redis
// outage slows a request by a fraction of a second at most.
const redisTimeout = 200 * time.Millisecond

// NewRedis connects with a redis:// or rediss:// URL.
func NewRedis(url string) (*Redis, error) {
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, err
	}
	opt.DialTimeout = redisTimeout // the TLS dialer ignores the context
	opt.ReadTimeout = redisTimeout
	opt.WriteTimeout = redisTimeout
	opt.ContextTimeoutEnabled = true
	return &Redis{C: redis.NewClient(opt), Prefix: "flutics:rl:"}, nil
}

var gcraScript = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000000 + tonumber(t[2])
local interval = tonumber(ARGV[1])
local tau = tonumber(ARGV[2])
local tat = tonumber(redis.call('GET', KEYS[1]) or now)
if tat < now then tat = now end
local new = tat + interval
if new - now > tau then return 0 end
redis.call('SET', KEYS[1], string.format('%.0f', new), 'PX', math.floor((new - now) / 1000) + 1000)
return 1
`)

func (r *Redis) Kind() string { return "redis" }

func (r *Redis) Allow(ctx context.Context, key string, n int, per time.Duration) (bool, error) {
	t, tau := gcra(n, per)
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	v, err := gcraScript.Run(ctx, r.C, []string{r.Prefix + SpecKey(key, n, per)}, t, tau).Int()
	if err != nil {
		return false, err
	}
	return v == 1, nil
}

func (r *Redis) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	return r.C.Ping(ctx).Err()
}

// Close releases connections.
func (r *Redis) Close() error { return r.C.Close() }
