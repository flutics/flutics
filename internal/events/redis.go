package events

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisConfig configures the Redis Streams adapter. Works with Amazon
// ElastiCache / MemoryDB (enable TLS and set the AUTH token as password).
type RedisConfig struct {
	Addr     string `json:"addr"` // host:port
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	DB       int    `json:"db,omitempty"`
	TLS      bool   `json:"tls,omitempty"`
	Stream   string `json:"stream,omitempty"` // default meadow:events
	// MaxLen caps the stream (approximate trimming); default 100000.
	MaxLen int64 `json:"max_len,omitempty"`
	// ClaimIdle is how long a delivery may stay unacknowledged before another
	// worker reclaims it; default 30s.
	ClaimIdle time.Duration `json:"-"`
	Block     time.Duration `json:"-"`
}

// ParseRedisURL turns redis://user:pass@host:6379/0 (rediss:// for TLS) into a config.
func ParseRedisURL(raw string) (RedisConfig, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "redis" && u.Scheme != "rediss") || u.Host == "" {
		return RedisConfig{}, errors.New("redis URL must look like redis://[user:pass@]host:6379/0 or rediss://...")
	}
	c := RedisConfig{Addr: u.Host, TLS: u.Scheme == "rediss"}
	if !strings.Contains(c.Addr, ":") {
		c.Addr += ":6379"
	}
	if u.User != nil {
		c.Username = u.User.Username()
		c.Password, _ = u.User.Password()
		if c.Password == "" && c.Username != "" {
			c.Password, c.Username = c.Username, ""
		}
	}
	if p := strings.Trim(u.Path, "/"); p != "" {
		if c.DB, err = strconv.Atoi(p); err != nil {
			return RedisConfig{}, errors.New("redis URL database must be a number")
		}
	}
	return c, nil
}

// Redis implements Queue on Redis Streams with consumer groups.
type Redis struct {
	cfg      RedisConfig
	rdb      *redis.Client
	consumer string
}

// NewRedis connects lazily; Check pings the server.
func NewRedis(c RedisConfig) (*Redis, error) {
	if c.Stream == "" {
		c.Stream = "meadow:events"
	}
	if c.MaxLen == 0 {
		c.MaxLen = 100000
	}
	if c.ClaimIdle == 0 {
		c.ClaimIdle = 30 * time.Second
	}
	if c.Block == 0 {
		c.Block = 2 * time.Second
	}
	opt := &redis.Options{Addr: c.Addr, Username: c.Username, Password: c.Password, DB: c.DB,
		DialTimeout: 5 * time.Second, ReadTimeout: c.Block + 5*time.Second}
	if c.TLS {
		host := c.Addr
		if i := strings.LastIndex(host, ":"); i > 0 {
			host = host[:i]
		}
		opt.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
	}
	h, _ := os.Hostname()
	return &Redis{cfg: c, rdb: redis.NewClient(opt), consumer: fmt.Sprintf("%s-%d-%s", h, os.Getpid(), NewID()[:8])}, nil
}

func (r *Redis) Kind() string { return KindRedis }

func (r *Redis) Publish(ctx context.Context, ev Event) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return r.rdb.XAdd(ctx, &redis.XAddArgs{Stream: r.cfg.Stream, MaxLen: r.cfg.MaxLen, Approx: true,
		Values: map[string]any{"type": ev.Type, "event": b}}).Err()
}

func (r *Redis) ensureGroup(ctx context.Context, group string) error {
	err := r.rdb.XGroupCreateMkStream(ctx, r.cfg.Stream, group, "$").Err()
	if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	return nil
}

func decodeRedis(m redis.XMessage) (Event, error) {
	var ev Event
	raw, _ := m.Values["event"].(string)
	err := json.Unmarshal([]byte(raw), &ev)
	return ev, err
}

// Consume reads new entries with XREADGROUP and, in the background, reclaims
// entries other workers left unacknowledged for longer than ClaimIdle.
func (r *Redis) Consume(ctx context.Context, group string, h Handler) error {
	if err := r.ensureGroup(ctx, group); err != nil {
		return err
	}
	consumer := r.consumer + "-" + NewID()[:4]
	go r.reclaim(ctx, group, consumer, h)
	for ctx.Err() == nil {
		res, err := r.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{Group: group, Consumer: consumer, Streams: []string{r.cfg.Stream, ">"},
			Count: 32, Block: r.cfg.Block}).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) || ctx.Err() != nil {
				continue
			}
			if strings.Contains(err.Error(), "NOGROUP") {
				r.ensureGroup(ctx, group)
				continue
			}
			sleep(ctx, time.Second)
			continue
		}
		for _, st := range res {
			for _, m := range st.Messages {
				r.handle(ctx, group, m, 1, h)
			}
		}
	}
	return ctx.Err()
}

func (r *Redis) handle(ctx context.Context, group string, m redis.XMessage, attempt int, h Handler) {
	ev, err := decodeRedis(m)
	if err != nil {
		r.rdb.XAck(ctx, r.cfg.Stream, group, m.ID) // poison message
		return
	}
	if h(ctx, Delivery{Event: ev, Attempt: attempt}) == nil {
		r.rdb.XAck(ctx, r.cfg.Stream, group, m.ID)
	}
}

func (r *Redis) reclaim(ctx context.Context, group, consumer string, h Handler) {
	tick := time.NewTicker(max(r.cfg.ClaimIdle/3, 100*time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		pend, err := r.rdb.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: r.cfg.Stream, Group: group, Idle: r.cfg.ClaimIdle,
			Start: "-", End: "+", Count: 50}).Result()
		if err != nil {
			continue
		}
		for _, p := range pend {
			if p.RetryCount >= MaxDeliveries {
				r.rdb.XAck(ctx, r.cfg.Stream, group, p.ID)
				continue
			}
			msgs, err := r.rdb.XClaim(ctx, &redis.XClaimArgs{Stream: r.cfg.Stream, Group: group, Consumer: consumer,
				MinIdle: r.cfg.ClaimIdle, Messages: []string{p.ID}}).Result()
			if err != nil {
				continue
			}
			for _, m := range msgs {
				r.handle(ctx, group, m, int(p.RetryCount)+1, h)
			}
		}
	}
}

func (r *Redis) Check(ctx context.Context) error {
	if err := r.rdb.Ping(ctx).Err(); err != nil {
		return err
	}
	// Streams need Redis 5+; XINFO on a missing key returns an error we ignore.
	return nil
}

func (r *Redis) Close() error { return r.rdb.Close() }

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
