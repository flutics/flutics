package ratelimit

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis runs GCRA in a Lua script (atomic per key, server clock). Works with
// Redis, Valkey and ElastiCache, including TLS (rediss://).
type Redis struct {
	C       redis.UniversalClient
	Prefix  string
	Timeout time.Duration // zero → RedisTimeout
}

// RedisTimeout bounds each Redis call, dial and retries included. A request
// that checks several limits waits that long for each.
const RedisTimeout = 200 * time.Millisecond

// NewRedis connects with a redis:// or rediss:// URL.
func NewRedis(url string) (*Redis, error) {
	opt, err := redis.ParseURL(url)
	if err != nil { // the parse error can quote the URL, password included
		return nil, errors.New("not a valid redis:// or rediss:// URL")
	}
	opt.DialTimeout = RedisTimeout
	opt.ReadTimeout = RedisTimeout
	opt.WriteTimeout = RedisTimeout
	opt.ContextTimeoutEnabled = true
	if opt.TLSConfig != nil { // go-redis dials TLS without the context
		opt.Dialer = (&tls.Dialer{NetDialer: &net.Dialer{Timeout: RedisTimeout, KeepAlive: 5 * time.Minute}, Config: opt.TLSConfig}).DialContext
	}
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
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(r.Timeout, RedisTimeout))
	defer cancel()
	v, err := gcraScript.Run(ctx, r.C, []string{r.Prefix + SpecKey(key, n, per)}, t, tau).Int()
	if err != nil {
		return false, err
	}
	return v == 1, nil
}

func (r *Redis) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(r.Timeout, RedisTimeout))
	defer cancel()
	return r.C.Ping(ctx).Err()
}

// Close releases connections.
func (r *Redis) Close() error { return r.C.Close() }
