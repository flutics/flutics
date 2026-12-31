package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"

	"github.com/flutics/flutics/internal/manifest"
)

const errCodeRawSQLPublish = "raw_sql_not_allowed"

const (
	rawSQLAuthMarketplace   = "marketplace_signature"
	rawSQLAuthInstanceAdmin = "instance_admin"
)

var rawSQLFields = []struct {
	name  string
	stmts func(*manifest.Table) []string
}{
	{"hooks", func(t *manifest.Table) []string { return t.Hooks }},
	{"migrate", func(t *manifest.Table) []string { return t.Migrate }},
	{"post_migrate", func(t *manifest.Table) []string { return t.PostMigrate }},
}

func firstRawSQLField(m *manifest.Manifest) (table, field string, ok bool) {
	for _, t := range m.Tables {
		for _, f := range rawSQLFields {
			if len(f.stmts(t)) > 0 {
				return t.Name, f.name, true
			}
		}
	}
	return "", "", false
}

func rawSQLSHA256(m *manifest.Manifest) string {
	h := sha256.New()
	for _, t := range m.Tables {
		for _, f := range rawSQLFields {
			stmts := f.stmts(t)
			for _, stmt := range stmts {
				io.WriteString(h, t.Name+"\n"+f.name+"\n"+stmt+"\n")
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) authorizeRawSQLPublish(ctx context.Context, in PublishInput, m *manifest.Manifest) (string, error) {
	if _, _, ok := firstRawSQLField(m); !ok {
		return "", nil
	}
	if in.MarketplaceVerified {
		return rawSQLAuthMarketplace, nil
	}
	if !s.Cfg.Cell.Mode && in.AllowRawSQL && s.IsInstanceAdmin(ctx, in.ActorID) &&
		in.Trigger != "mcp" && in.Trigger != "git" {
		return rawSQLAuthInstanceAdmin, nil
	}
	table, field, _ := firstRawSQLField(m)
	hint := "an instance admin can publish it with --allow-raw-sql"
	if s.Cfg.Cell.Mode {
		hint = "only signed marketplace apps may contain it on hosted Flutics"
	}
	return "", codedErr(403, errCodeRawSQLPublish, "tables.%s.%s: raw SQL at publish is not allowed; %s", table, field, hint)
}
