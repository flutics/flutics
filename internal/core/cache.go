package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/metrics"
	"github.com/flutics/flutics/internal/ratelimit"
)

var cacheKeyRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,200}$`)

// cacheKey builds the Redis key from server-side ids. The caller's key comes
// last and is restricted by cacheKeyRe, so it cannot leave its prefix.
func (s *Service) cacheKey(rt *appRuntime, ns *manifest.CacheNamespace, userID, key string) string {
	scope := "u:" + userID
	if ns.Shared {
		scope = "s"
	}
	return "flutics:" + s.Cfg.Cell.CellID + ":" + rt.OrgID + ":" + rt.AppID + ":c:" + ns.Name + ":" + scope + ":" + key
}

const (
	maxCacheRows    = 50 // per action
	maxCacheValue   = 16 << 10
	maxCacheEntries = 1000 // live entries per app
)

type cacheEntry struct {
	key, value string // an empty value deletes
	ttl        time.Duration
}

// cacheRows runs the action's cache selects in tx under the app role, so RLS
// applies. Nothing reaches Redis until the caller commits and calls writeCache.
// Without a user, only shared namespaces are written. Anonymous and external
// callers delete but never store, so they cannot choose what others read or fill
// the app's entry limit. The last row for a key wins.
func (s *Service) cacheRows(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, binds map[string]string, id *Identity) ([]cacheEntry, error) {
	if s.Cache == nil {
		return nil, nil
	}
	out, at, count := []cacheEntry{}, map[string]int{}, 0
	for _, cw := range rt.C.Caches[a.ID] {
		ns := rt.M.CacheNamespace(cw.Namespace)
		if !ns.Shared && id.UserID == "" {
			continue
		}
		ttl, err := time.ParseDuration(ns.TTL)
		if err != nil {
			return nil, err
		}
		params := []any{}
		for _, name := range cw.Params {
			if v, ok := binds[name]; ok {
				params = append(params, v)
			} else {
				params = append(params, nil)
			}
		}
		// An oversized value comes back null with its size, and a long key cut
		// one character past the limit, so neither is ever loaded whole.
		rows, err := tx.Query(ctx, fmt.Sprintf(`select k, coalesce(octet_length(v), 0), case when octet_length(v) <= %d then v end
			from (select left(e.key::text, 201) as k, to_jsonb(e.value)::text as v from (%s
			) e limit %d) r`, maxCacheValue, cw.SQL, maxCacheRows+1), params...)
		if err != nil {
			return nil, mapPgErr(err)
		}
		for rows.Next() {
			var key, value *string
			var size int
			if err := rows.Scan(&key, &size, &value); err != nil {
				rows.Close()
				return nil, mapPgErr(err)
			}
			switch {
			case key == nil || !cacheKeyRe.MatchString(*key):
				err = errf(500, "cache %s: key must match %s", ns.Name, cacheKeyRe)
			case size > maxCacheValue:
				err = errf(500, "cache %s: a value is over %d bytes", ns.Name, maxCacheValue)
			case count == maxCacheRows:
				err = errf(500, "action %s caches more than %d entries", a.ID, maxCacheRows)
			}
			if err != nil {
				rows.Close()
				return nil, err
			}
			count++
			e := cacheEntry{key: s.cacheKey(rt, ns, id.UserID, *key), ttl: ttl}
			if value != nil && *value != "null" {
				if id.Kind != "internal" {
					continue
				}
				e.value = *value
			}
			if i, ok := at[e.key]; ok {
				out[i] = e
				continue
			}
			at[e.key] = len(out)
			out = append(out, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, mapPgErr(err)
		}
	}
	return out, nil
}

// cacheWriteScript stores entries. KEYS[1] indexes the app's live entries by
// expiry time, which bounds how many one app can hold. A new key over the bound
// is dropped; the script returns how many were. SET must stay the first write:
// a full Redis (noeviction) then refuses it, but once a script has written
// anything, Redis lets the rest through.
var cacheWriteScript = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local live = '(' .. string.format('%.0f', now)
local dropped = 0
for i = 2, #KEYS do
  local value, ttl = ARGV[2*i-2], tonumber(ARGV[2*i-1])
  local score = redis.call('ZSCORE', KEYS[1], KEYS[i])
  if (score and tonumber(score) > now) or redis.call('ZCOUNT', KEYS[1], live, '+inf') < tonumber(ARGV[1]) then
    redis.call('SET', KEYS[i], value, 'PX', ttl)
    redis.call('ZADD', KEYS[1], now + ttl, KEYS[i])
  else
    dropped = dropped + 1
  end
end
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now)
redis.call('PEXPIRE', KEYS[1], 86400000)
return dropped
`)

// writeCache applies a committed action's cache writes. The action has already
// succeeded: a failure is counted and leaves old values until their TTL.
func (s *Service) writeCache(ctx context.Context, rt *appRuntime, entries []cacheEntry) {
	if len(entries) == 0 {
		return
	}
	index := "flutics:" + s.Cfg.Cell.CellID + ":" + rt.OrgID + ":" + rt.AppID + ":ci"
	keys, args, deletes := []string{index}, []any{maxCacheEntries}, []string{}
	for _, e := range entries {
		if e.value == "" {
			deletes = append(deletes, e.key)
			continue
		}
		keys = append(keys, e.key)
		args = append(args, e.value, e.ttl.Milliseconds())
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ratelimit.RedisTimeout)
	defer cancel()
	failed := func(err error) {
		metrics.CacheErrors.WithLabelValues("set").Inc()
		slog.WarnContext(ctx, "cache write failed", "app", rt.Slug, "err", err)
	}
	// Deletes are plain commands: a full Redis still takes them.
	if len(deletes) > 0 {
		if _, err := s.Cache.Pipelined(ctx, func(p redis.Pipeliner) error {
			p.Del(ctx, deletes...)
			p.ZRem(ctx, index, deletes)
			return nil
		}); err != nil {
			failed(err)
			return
		}
	}
	if len(keys) == 1 {
		return
	}
	dropped, err := cacheWriteScript.Run(ctx, s.Cache, keys, args...).Int()
	if err != nil {
		failed(err)
		return
	}
	if dropped > 0 {
		metrics.CacheErrors.WithLabelValues("limit").Add(float64(dropped))
		slog.WarnContext(ctx, "cache entry limit reached", "app", rt.Slug, "dropped", dropped, "limit", maxCacheEntries)
	}
}

// CacheGet reads one entry of an app's cache namespace. A miss, a Redis outage
// and a server without Redis all return nil. The caller must have checked that
// userID may open the app.
func (s *Service) CacheGet(ctx context.Context, appID, userID, namespace, key string) (json.RawMessage, error) {
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, err
	}
	ns := rt.M.CacheNamespace(namespace)
	if ns == nil {
		return nil, errf(404, "cache namespace %q is not declared in %s's manifest", namespace, rt.Slug)
	}
	if !cacheKeyRe.MatchString(key) {
		return nil, errf(400, "key must match %s", cacheKeyRe)
	}
	if !s.Limiter.Allow(ctx, "cache:"+userID+":"+appID, 600, time.Minute) {
		return nil, codedErr(429, "rate_limited", "rate limit exceeded")
	}
	if s.Cache == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, ratelimit.RedisTimeout)
	defer cancel()
	v, err := s.Cache.Get(ctx, s.cacheKey(rt, ns, userID, key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil || !json.Valid(v) {
		metrics.CacheErrors.WithLabelValues("get").Inc()
		return nil, nil
	}
	return v, nil
}
