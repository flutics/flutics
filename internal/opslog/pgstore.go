package opslog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flutics/flutics/internal/org"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultRetentionDays = 7
	maxRows              = 50000
	queryLimitMax        = 200
	batchMax             = 64
	flushEvery           = 150 * time.Millisecond
	queueCap             = 4096
)

// Store persists operator logs in Postgres.
type Store struct {
	pool          *pgxpool.Pool
	retentionDays int
	log           *slog.Logger
	ch            chan Entry
	startOnce     sync.Once
}

// Entry is one stored log row.
type Entry struct {
	RecordedAt time.Time
	Kind       string // access | error
	Level      string
	Message    string
	RequestID  string
	Route      string
	Status     *int
	Attrs      map[string]any
}

// QueryFilter lists optional GET filters.
type QueryFilter struct {
	Since       *time.Time
	Level       string
	StatusClass string // 4xx | 5xx
	Route       string
	RequestID   string
	Limit       int
}

// AccessRow is one access log for the cell admin API.
type AccessRow struct {
	ID           int64          `json:"id"`
	RecordedAt   time.Time      `json:"recorded_at"`
	Kind         string         `json:"kind"`
	Level        string         `json:"level"`
	Message      string         `json:"message"`
	RequestID    string         `json:"request_id,omitempty"`
	Route        string         `json:"route,omitempty"`
	Status       *int           `json:"status,omitempty"`
	Attrs        map[string]any `json:"attrs,omitempty"`
	MatchedError *ErrorRow      `json:"matched_error,omitempty"`
}

// ErrorRow is a stored handler error.
type ErrorRow struct {
	ID         int64          `json:"id"`
	RecordedAt time.Time      `json:"recorded_at"`
	Kind       string         `json:"kind"`
	Level      string         `json:"level"`
	Message    string         `json:"message"`
	RequestID  string         `json:"request_id,omitempty"`
	Attrs      map[string]any `json:"attrs,omitempty"`
}

// NewStore opens the async writer and retention loop.
func NewStore(pool *pgxpool.Pool, retentionDays int, log *slog.Logger) *Store {
	if retentionDays <= 0 {
		retentionDays = defaultRetentionDays
	}
	if log == nil {
		log = slog.Default()
	}
	return &Store{pool: pool, retentionDays: retentionDays, log: log, ch: make(chan Entry, queueCap)}
}

// Start begins batch inserts and periodic pruning.
func (s *Store) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		go s.writerLoop(ctx)
		go s.retentionLoop(ctx)
	})
}

func (s *Store) Enqueue(e Entry) {
	if s == nil || s.ch == nil {
		return
	}
	select {
	case s.ch <- e:
	default:
		// Drop when saturated; operator logs must not block requests.
	}
}

func (s *Store) writerLoop(ctx context.Context) {
	tick := time.NewTicker(flushEvery)
	defer tick.Stop()
	buf := make([]Entry, 0, batchMax)
	flush := func() {
		if len(buf) == 0 {
			return
		}
		if err := s.insertBatch(context.WithoutCancel(ctx), buf); err != nil {
			s.log.ErrorContext(ctx, "operator log batch failed", "n", len(buf), "err", err)
		}
		buf = buf[:0]
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case e := <-s.ch:
			buf = append(buf, e)
			if len(buf) >= batchMax {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

func (s *Store) insertBatch(ctx context.Context, rows []Entry) error {
	ctx = org.WithSystem(ctx)
	batch := &pgx.Batch{}
	q := `insert into flutics.operator_log_entries (recorded_at, kind, level, message, request_id, route, status, attrs)
values ($1,$2,$3,$4,$5,$6,$7,$8)`
	for _, e := range rows {
		attrs, err := json.Marshal(e.Attrs)
		if err != nil {
			attrs = []byte("{}")
		}
		var status any
		if e.Status != nil {
			status = *e.Status
		}
		batch.Queue(q, e.RecordedAt, e.Kind, e.Level, e.Message, e.RequestID, e.Route, status, attrs)
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range rows {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) retentionLoop(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	s.prune(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.prune(ctx)
		}
	}
}

func (s *Store) prune(ctx context.Context) {
	ctx = org.WithSystem(ctx)
	cutoff := time.Now().Add(-time.Duration(s.retentionDays) * 24 * time.Hour)
	_, _ = s.pool.Exec(ctx, `delete from flutics.operator_log_entries where recorded_at < $1`, cutoff)
	_, _ = s.pool.Exec(ctx, `
delete from flutics.operator_log_entries where id in (
  select id from flutics.operator_log_entries
  order by id desc offset $1
)`, maxRows)
}

// QueryAccess returns access rows with optional matched errors.
func (s *Store) QueryAccess(ctx context.Context, f QueryFilter) ([]AccessRow, error) {
	if s == nil || s.pool == nil {
		return nil, errors.New("no store")
	}
	ctx = org.WithSystem(ctx)
	limit := f.Limit
	if limit <= 0 {
		limit = queryLimitMax
	}
	if limit > queryLimitMax {
		limit = queryLimitMax
	}
	var (
		args []any
		b    strings.Builder
		n    int
	)
	b.WriteString(`select id, recorded_at, kind, level, message, request_id, route, status, attrs
from flutics.operator_log_entries where kind = 'access'`)
	if f.Since != nil {
		n++
		fmt.Fprintf(&b, " and recorded_at >= $%d", n)
		args = append(args, *f.Since)
	}
	if f.Level != "" {
		n++
		fmt.Fprintf(&b, " and level = $%d", n)
		args = append(args, strings.ToUpper(f.Level))
	}
	if f.Route != "" {
		n++
		fmt.Fprintf(&b, " and route = $%d", n)
		args = append(args, f.Route)
	}
	if f.RequestID != "" {
		n++
		fmt.Fprintf(&b, " and request_id = $%d", n)
		args = append(args, f.RequestID)
	}
	switch f.StatusClass {
	case "4xx":
		b.WriteString(" and status >= 400 and status < 500")
	case "5xx":
		b.WriteString(" and status >= 500 and status < 600")
	}
	n++
	fmt.Fprintf(&b, " order by recorded_at desc limit $%d", n)
	args = append(args, limit)

	rows, err := s.pool.Query(ctx, b.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AccessRow, 0, limit)
	reqIDs := make([]string, 0, limit)
	seen := map[string]struct{}{}
	for rows.Next() {
		var ar AccessRow
		var attrs []byte
		var status *int
		if err := rows.Scan(&ar.ID, &ar.RecordedAt, &ar.Kind, &ar.Level, &ar.Message, &ar.RequestID, &ar.Route, &status, &attrs); err != nil {
			return nil, err
		}
		ar.Status = status
		if len(attrs) > 0 {
			_ = json.Unmarshal(attrs, &ar.Attrs)
		}
		out = append(out, ar)
		if ar.RequestID != "" {
			if _, ok := seen[ar.RequestID]; !ok {
				seen[ar.RequestID] = struct{}{}
				reqIDs = append(reqIDs, ar.RequestID)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(reqIDs) == 0 {
		return out, nil
	}
	errs, err := s.latestErrorsByRequestID(ctx, reqIDs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if e, ok := errs[out[i].RequestID]; ok {
			cp := e
			out[i].MatchedError = &cp
		}
	}
	return out, nil
}

func (s *Store) latestErrorsByRequestID(ctx context.Context, ids []string) (map[string]ErrorRow, error) {
	rows, err := s.pool.Query(ctx, `
select distinct on (request_id) id, recorded_at, kind, level, message, request_id, attrs
from flutics.operator_log_entries
where kind = 'error' and request_id = any($1)
order by request_id, recorded_at desc`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]ErrorRow, len(ids))
	for rows.Next() {
		var er ErrorRow
		var attrs []byte
		if err := rows.Scan(&er.ID, &er.RecordedAt, &er.Kind, &er.Level, &er.Message, &er.RequestID, &attrs); err != nil {
			return nil, err
		}
		if len(attrs) > 0 {
			_ = json.Unmarshal(attrs, &er.Attrs)
		}
		out[er.RequestID] = er
	}
	return out, rows.Err()
}

// RetentionDaysFromEnv reads FLUTICS_OPERATOR_LOG_RETENTION_DAYS.
func RetentionDaysFromEnv() int {
	v := strings.TrimSpace(osGetenv("FLUTICS_OPERATOR_LOG_RETENTION_DAYS"))
	if v == "" {
		return defaultRetentionDays
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return defaultRetentionDays
	}
	return n
}

// StoreEnabled reports whether the operator log store should attach.
func StoreEnabled() bool {
	return strings.ToLower(strings.TrimSpace(osGetenv("FLUTICS_OPERATOR_LOG_STORE"))) != "off"
}

var osGetenv = func(k string) string { return "" } // overridden in env.go
