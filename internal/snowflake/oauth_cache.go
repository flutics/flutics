package snowflake

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// AccessTokenCache stores OAuth access tokens keyed by user|connection.
type AccessTokenCache struct {
	mu     sync.Mutex
	once   sync.Once
	tokens map[string]tokenEntry
	g      singleflight.Group
}

type tokenEntry struct {
	access string
	exp    time.Time
}

// OAuthCacheKey builds the cache key for a user and connection.
func OAuthCacheKey(userID, connectionID string) string {
	return userID + "|" + connectionID
}

func (c *AccessTokenCache) init() {
	c.once.Do(func() {
		c.mu.Lock()
		if c.tokens == nil {
			c.tokens = map[string]tokenEntry{}
		}
		c.mu.Unlock()
	})
}

// Token returns a cached access token or runs refresh once for concurrent callers.
func (c *AccessTokenCache) Token(ctx context.Context, key string, refresh func(context.Context) (access string, exp time.Time, err error)) (string, error) {
	c.init()
	c.mu.Lock()
	if e, ok := c.tokens[key]; ok && time.Now().Before(e.exp) {
		tok := e.access
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()
	v, err, _ := c.g.Do(key, func() (any, error) {
		c.mu.Lock()
		if e, ok := c.tokens[key]; ok && time.Now().Before(e.exp) {
			tok := e.access
			c.mu.Unlock()
			return tok, nil
		}
		c.mu.Unlock()
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		access, exp, err := refresh(refreshCtx)
		if err != nil {
			return nil, err
		}
		if access == "" {
			return nil, fmt.Errorf("empty access token")
		}
		c.mu.Lock()
		c.tokens[key] = tokenEntry{access: access, exp: exp}
		c.mu.Unlock()
		return access, nil
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

// Invalidate drops one cached access token.
func (c *AccessTokenCache) Invalidate(key string) {
	c.mu.Lock()
	delete(c.tokens, key)
	c.mu.Unlock()
}

// InvalidateConnection drops cached tokens for every user on a connection.
func (c *AccessTokenCache) InvalidateConnection(connectionID string) {
	suffix := "|" + connectionID
	c.mu.Lock()
	for k := range c.tokens {
		if strings.HasSuffix(k, suffix) {
			delete(c.tokens, k)
		}
	}
	c.mu.Unlock()
}
