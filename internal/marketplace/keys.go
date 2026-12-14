package marketplace

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

var ErrUnknownKey = errors.New("unknown marketplace signing key")

type keyEntry struct {
	Kid       string `json:"kid"`
	Alg       string `json:"alg"`
	PublicKey string `json:"public_key"`
}

// KeySet caches control-plane marketplace signing keys from GET /marketplace/v1/keys.
type KeySet struct {
	base string
	http *http.Client

	mu      sync.Mutex
	keys    map[string]ed25519.PublicKey
	fetched time.Time
	ttl     time.Duration
}

func NewKeySet(baseURL string, httpClient *http.Client) *KeySet {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &KeySet{
		base: strings.TrimRight(baseURL, "/"),
		http: httpClient,
		ttl:  5 * time.Minute,
	}
}

func (k *KeySet) resolve(ctx context.Context, kid string, allowRefetch bool) (ed25519.PublicKey, error) {
	kid = strings.TrimSpace(kid)
	if kid == "" {
		return nil, ErrUnknownKey
	}
	if pub, ok, fresh := k.lookup(kid); ok {
		return pub, nil
	} else if fresh && !allowRefetch {
		return nil, ErrUnknownKey
	}
	if refetched := k.refetch(ctx, allowRefetch); refetched {
		if pub, ok, _ := k.lookup(kid); ok {
			return pub, nil
		}
	}
	return nil, ErrUnknownKey
}

func (k *KeySet) lookup(kid string) (ed25519.PublicKey, bool, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	fresh := len(k.keys) > 0 && time.Since(k.fetched) < k.ttl
	pub, ok := k.keys[kid]
	return pub, ok && fresh, fresh
}

func (k *KeySet) refetch(ctx context.Context, allow bool) bool {
	k.mu.Lock()
	empty := len(k.keys) == 0
	fresh := !empty && time.Since(k.fetched) < k.ttl
	k.mu.Unlock()
	if !empty && fresh && !allow {
		return false
	}
	if empty || !fresh || allow {
		if err := k.fetch(ctx); err != nil {
			return false
		}
		return true
	}
	return false
}

func (k *KeySet) fetch(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.base+"/marketplace/v1/keys", nil)
	if err != nil {
		return err
	}
	res, err := k.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("marketplace keys: HTTP %d", res.StatusCode)
	}
	var out struct {
		Keys []keyEntry `json:"keys"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return err
	}
	m := make(map[string]ed25519.PublicKey, len(out.Keys))
	for _, e := range out.Keys {
		if e.Alg != "" && e.Alg != "EdDSA" {
			continue
		}
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(e.PublicKey))
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return fmt.Errorf("bad marketplace public_key for kid %q", e.Kid)
		}
		m[e.Kid] = ed25519.PublicKey(raw)
	}
	k.mu.Lock()
	k.keys = m
	k.fetched = time.Now()
	k.mu.Unlock()
	return nil
}

// SetKeysForTest replaces the cached key set (tests only).
func (k *KeySet) SetKeysForTest(keys map[string]ed25519.PublicKey) {
	k.mu.Lock()
	k.keys = keys
	k.fetched = time.Now()
	k.mu.Unlock()
}
