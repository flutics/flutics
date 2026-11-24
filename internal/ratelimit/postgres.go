package ratelimit

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres keeps one GCRA timestamp per key in an unlogged table
// (flutics.rate_limits by default). One statement per check: the upsert only
// advances the timestamp when the request fits, and RETURNING tells us whether
// it did.
type Postgres struct {
	DB    *pgxpool.Pool
	Table string // schema-qualified, trusted (not user input)
}

// NewPostgres uses flutics.rate_limits.
func NewPostgres(db *pgxpool.Pool) *Postgres { return &Postgres{DB: db, Table: "flutics.rate_limits"} }

func (p *Postgres) Kind() string { return "postgres" }

func (p *Postgres) Allow(ctx context.Context, key string, n int, per time.Duration) (bool, error) {
	t, tau := gcra(n, per)
	var one int
	err := p.DB.QueryRow(ctx, `insert into `+p.Table+` as b (key, tat) values ($1, clock_timestamp() + make_interval(secs => $2::float8 / 1e6))
		on conflict (key) do update set tat = greatest(b.tat, clock_timestamp()) + make_interval(secs => $2::float8 / 1e6)
		where greatest(b.tat, clock_timestamp()) + make_interval(secs => $2::float8 / 1e6) - clock_timestamp() <= make_interval(secs => $3::float8 / 1e6)
		returning 1`, SpecKey(key, n, per), t, tau).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Cleanup deletes keys whose budget is fully restored.
func (p *Postgres) Cleanup(ctx context.Context) (int64, error) {
	tag, err := p.DB.Exec(ctx, `delete from `+p.Table+` where tat < now() - interval '1 minute'`)
	return tag.RowsAffected(), err
}

func (p *Postgres) Ping(ctx context.Context) error { return p.DB.Ping(ctx) }
