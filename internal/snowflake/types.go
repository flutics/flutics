package snowflake

import (
	"context"
	"time"
)

// Statement is a SQL API v2 request.
type Statement struct {
	SQL       string
	Binds     []Bind
	Role      string
	Warehouse string
	Database  string
	Schema    string
	Timeout   time.Duration
	QueryTag  string
	MaxRows   int
	MaxBytes  int
}

type Bind struct {
	Type  string
	Value *string
}

type Column struct {
	Name      string
	Type      string
	Scale     int
	Precision int
	Nullable  bool
}

type Result struct {
	Columns   []Column
	Rows      [][]any
	Truncated bool
	QueryID   string
	Elapsed   time.Duration
}

// Auth produces Authorization headers.
type Auth interface {
	Header(ctx context.Context) (token, tokenType string, err error)
}

// Executor runs statements.
type Executor interface {
	Execute(ctx context.Context, account string, a Auth, st Statement) (*Result, error)
}
