package rbac

import (
	"context"
	"sync"
	"time"
)

const (
	effectiveCacheMax = 2048
	effectiveCacheTTL = 60 * time.Second
)

type effCacheKey struct {
	orgID, userID, wsID, folderID string
	orgEpoch, wsEpoch             int64
}

type effCacheEntry struct {
	perms Set
	at    time.Time
}

var (
	effCacheMu sync.Mutex
	effCache   = map[effCacheKey]effCacheEntry{}
	effOrder   []effCacheKey
)

func effectiveCached(ctx context.Context, db Querier, userID, workspaceID, folderID string, loader func(context.Context, Querier, string, string, *string) (Set, error)) (Set, error) {
	orgEpoch, wsEpoch, err := loadGrantEpochs(ctx, db, workspaceID)
	if err != nil {
		return loader(ctx, db, userID, workspaceID, folderPtr(folderID))
	}
	var orgID string
	_ = db.QueryRow(ctx, `select org_id::text from flutics.workspaces where id = $1`, workspaceID).Scan(&orgID)
	key := effCacheKey{orgID: orgID, userID: userID, wsID: workspaceID, folderID: folderID, orgEpoch: orgEpoch, wsEpoch: wsEpoch}
	now := time.Now()
	effCacheMu.Lock()
	if e, ok := effCache[key]; ok && now.Sub(e.at) < effectiveCacheTTL {
		out := cloneSet(e.perms)
		effCacheMu.Unlock()
		return out, nil
	}
	effCacheMu.Unlock()

	perms, err := loader(ctx, db, userID, workspaceID, folderPtr(folderID))
	if err != nil {
		return nil, err
	}
	effCacheMu.Lock()
	if len(effCache) >= effectiveCacheMax && len(effOrder) > 0 {
		old := effOrder[0]
		effOrder = effOrder[1:]
		delete(effCache, old)
	}
	effCache[key] = effCacheEntry{perms: cloneSet(perms), at: now}
	effOrder = append(effOrder, key)
	effCacheMu.Unlock()
	return perms, nil
}

func folderPtr(folderID string) *string {
	if folderID == "" {
		return nil
	}
	return &folderID
}

func cloneSet(s Set) Set {
	out := Set{}
	for k, v := range s {
		out[k] = v
	}
	return out
}

func loadGrantEpochs(ctx context.Context, db Querier, workspaceID string) (orgEpoch, wsEpoch int64, err error) {
	err = db.QueryRow(ctx, `select o.grants_epoch, w.grants_epoch
		from flutics.workspaces w join flutics.orgs o on o.id = w.org_id
		where w.id = $1`, workspaceID).Scan(&orgEpoch, &wsEpoch)
	return
}

// InvalidateEffectiveCache clears the in-process effective-permission LRU (tests).
func InvalidateEffectiveCache() {
	effCacheMu.Lock()
	effCache = map[effCacheKey]effCacheEntry{}
	effOrder = nil
	effCacheMu.Unlock()
}
