package core

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flutics/flutics/internal/manifest"
)

// LinkedApp is an app whose current manifest declares links or search.
type LinkedApp struct {
	Slug, Name  string
	ID          string
	Links       map[string]string
	SearchQuery string
}

// SearchHit is one record found by the workspace search.
type SearchHit struct {
	App      string `json:"app"`
	AppName  string `json:"app_name"`
	Type     string `json:"type"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Path     string `json:"path,omitempty"` // in-app route from the app's links; empty when the type has none
}

const (
	searchPerApp  = 10
	searchTimeout = 5 * time.Second
	maxSearchQ    = 100
)

// LinkedApps lists the workspace's apps that declare `links:` or `search:`.
func (s *Service) LinkedApps(ctx context.Context, wsID string) ([]*LinkedApp, error) {
	rows, err := s.DB.Query(ctx, `select a.id, a.slug, a.name, v.manifest from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id
		where a.workspace_id = $1 and a.kind = 'app' and (v.manifest ? 'links' or v.manifest ? 'search')
		order by a.slug`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*LinkedApp
	for rows.Next() {
		var la LinkedApp
		var mj []byte
		if err := rows.Scan(&la.ID, &la.Slug, &la.Name, &mj); err != nil {
			return nil, err
		}
		m, err := manifest.FromJSON(mj)
		if err != nil {
			continue // a stored manifest that no longer parses is skipped, not fatal for the others
		}
		la.Links = m.Links
		if m.Search != nil {
			la.SearchQuery = m.Search.Query
		}
		out = append(out, &la)
	}
	return out, rows.Err()
}

// SearchApps runs every app's search query for q as the caller (RLS, groups and
// audience apply, since each runs through RunQuery) and merges the rows. Apps
// that refuse the caller are skipped; other failures are returned in errs.
// Ranking: exact title match, then title prefix, then title contains, then the
// rest; ties keep the app's own order.
func (s *Service) SearchApps(ctx context.Context, apps []*LinkedApp, q string, limit int, id *Identity) (hits []SearchHit, errs map[string]string) {
	q = strings.TrimSpace(q)
	errs = map[string]string{}
	if q == "" {
		return []SearchHit{}, errs
	}
	if r := []rune(q); len(r) > maxSearchQ {
		q = string(r[:maxSearchQ])
	}
	per := make([][]SearchHit, len(apps))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i, a := range apps {
		if a.SearchQuery == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, searchTimeout)
			defer cancel()
			res, err := s.RunQuery(cctx, a.ID, a.SearchQuery, map[string]any{"q": q}, id)
			if err != nil {
				if e, ok := err.(*Error); ok && (e.Status == 403 || e.Status == 404) {
					return
				}
				mu.Lock()
				errs[a.Slug] = err.Error()
				mu.Unlock()
				return
			}
			for _, row := range res.Rows {
				if len(per[i]) == searchPerApp {
					break
				}
				h := SearchHit{App: a.Slug, AppName: a.Name, Type: searchStr(row["type"]), ID: searchStr(row["id"]), Title: searchStr(row["title"]), Subtitle: searchStr(row["subtitle"])}
				if h.Type == "" || h.ID == "" || h.Title == "" {
					continue
				}
				if route, ok := a.Links[h.Type]; ok {
					h.Path = strings.Replace(route, "{id}", url.PathEscape(h.ID), 1)
				}
				per[i] = append(per[i], h)
			}
		}()
	}
	wg.Wait()
	for _, p := range per {
		hits = append(hits, p...)
	}
	lq := strings.ToLower(q)
	rank := func(h SearchHit) int {
		t := strings.ToLower(h.Title)
		switch {
		case t == lq:
			return 0
		case strings.HasPrefix(t, lq):
			return 1
		case strings.Contains(t, lq):
			return 2
		}
		return 3
	}
	sort.SliceStable(hits, func(i, j int) bool { return rank(hits[i]) < rank(hits[j]) })
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	if hits == nil {
		hits = []SearchHit{}
	}
	return hits, errs
}

func searchStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}
