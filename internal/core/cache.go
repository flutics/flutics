package core

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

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
