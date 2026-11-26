package vault

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PG implements Backend and Resealer against flutics.secrets.
type PG struct {
	DB       *pgxpool.Pool
	CellMode bool
	Ring     func() auth.KeyRing
	SealEnc  func(ctx context.Context, plain []byte) ([]byte, error)
	OpenEnc  func(ctx context.Context, enc []byte) ([]byte, error)

	lastUsedMu sync.Mutex
	lastUsed   map[string]time.Time
}

type boundPlain struct {
	N string `json:"n"`
	V string `json:"v"`
}

func bindingKey(s Scope, name string) string {
	ws := s.WorkspaceID
	if ws == "" {
		ws = "0"
	}
	uid := s.UserID
	if uid == "" {
		uid = "0"
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s", s.Kind, ws, uid, name)))
	return hex.EncodeToString(sum[:])
}

func (p *PG) scopeOrgID(ctx context.Context, s Scope) (uuid.UUID, error) {
	switch s.Kind {
	case "workspace":
		if s.WorkspaceID == "" {
			return uuid.UUID{}, fmt.Errorf("workspace scope requires workspace_id")
		}
		var id uuid.UUID
		err := p.DB.QueryRow(ctx, `select org_id from flutics.workspaces where id = $1`, s.WorkspaceID).Scan(&id)
		return id, err
	case "user":
		if s.UserID == "" {
			return uuid.UUID{}, fmt.Errorf("user scope requires user_id")
		}
		var id uuid.UUID
		err := p.DB.QueryRow(ctx, `select org_id from flutics.users where id = $1`, s.UserID).Scan(&id)
		return id, err
	default:
		return org.InsertUUID(ctx, p.CellMode)
	}
}

func (p *PG) sealValue(ctx context.Context, ring auth.KeyRing, s Scope, name string, plain []byte) ([]byte, int, error) {
	wrapped, err := json.Marshal(boundPlain{N: bindingKey(s, name), V: base64.StdEncoding.EncodeToString(plain)})
	if err != nil {
		return nil, 0, err
	}
	var enc []byte
	if p.SealEnc != nil {
		enc, err = p.SealEnc(ctx, wrapped)
	} else {
		enc, err = ring.Seal(wrapped)
	}
	if err != nil {
		return nil, 0, err
	}
	return enc, len(plain), nil
}

func (p *PG) openValue(ctx context.Context, ring auth.KeyRing, s Scope, name string, enc []byte) ([]byte, error) {
	var wrapped []byte
	var err error
	if p.OpenEnc != nil {
		wrapped, err = p.OpenEnc(ctx, enc)
	} else {
		wrapped, err = ring.Open(enc)
	}
	if err != nil {
		return nil, err
	}
	var bp boundPlain
	if err := json.Unmarshal(wrapped, &bp); err != nil {
		return nil, err
	}
	if bp.N != bindingKey(s, name) {
		return nil, fmt.Errorf("secret binding mismatch")
	}
	return base64.StdEncoding.DecodeString(bp.V)
}

func scopeCols(s Scope) (scope string, ws, uid any) {
	switch s.Kind {
	case "workspace":
		return s.Kind, s.WorkspaceID, nil
	case "user":
		return s.Kind, nil, s.UserID
	default:
		return "instance", nil, nil
	}
}

const metaSelect = `select id, scope, workspace_id, user_id, name, kind, description, version, byte_len,
	apps_may_use, created_by, updated_by, created_at, updated_at, last_used_at`

func scanMeta(scanner interface{ Scan(...any) error }) (Meta, error) {
	var m Meta
	var ws, uid, createdBy, updatedBy *string
	var lastUsed *time.Time
	err := scanner.Scan(&m.ID, &m.Scope.Kind, &ws, &uid, &m.Name, &m.Kind, &m.Description, &m.Version, &m.ByteLen,
		&m.AppsMayUse, &createdBy, &updatedBy, &m.CreatedAt, &m.UpdatedAt, &lastUsed)
	if err != nil {
		return m, err
	}
	if ws != nil {
		m.Scope.WorkspaceID = *ws
	}
	if uid != nil {
		m.Scope.UserID = *uid
	}
	if createdBy != nil {
		m.CreatedBy = *createdBy
	}
	if updatedBy != nil {
		m.UpdatedBy = *updatedBy
	}
	m.LastUsedAt = lastUsed
	return m, nil
}

func whereScope(scope string, ws, uid any) (string, []any) {
	return `scope = $1
		and coalesce(workspace_id,'00000000-0000-0000-0000-000000000000'::uuid) = coalesce($2::uuid,'00000000-0000-0000-0000-000000000000'::uuid)
		and coalesce(user_id,'00000000-0000-0000-0000-000000000000'::uuid) = coalesce($3::uuid,'00000000-0000-0000-0000-000000000000'::uuid)`, []any{scope, ws, uid}
}

// Put upserts a secret in scope.
func (p *PG) Put(ctx context.Context, s Scope, name string, in PutInput) (Meta, error) {
	if name == "" {
		return Meta{}, fmt.Errorf("name required")
	}
	scope, ws, uid := scopeCols(s)
	wclause, wargs := whereScope(scope, ws, uid)

	if in.Value != nil {
		if len(in.Value) > 64*1024 {
			return Meta{}, fmt.Errorf("secret value exceeds 64 KiB")
		}
		kind := in.Kind
		if kind == "" {
			q := fmt.Sprintf(`select kind from flutics.secrets where %s and name = $4`, wclause)
			args := append(wargs, name)
			err := p.DB.QueryRow(ctx, q, args...).Scan(&kind)
			if err == pgx.ErrNoRows {
				kind = "generic"
			} else if err != nil {
				return Meta{}, err
			}
		}
		enc, byteLen, err := p.sealValue(ctx, p.Ring(), s, name, in.Value)
		if err != nil {
			return Meta{}, err
		}
		apps := false
		if in.AppsMayUse != nil {
			apps = *in.AppsMayUse
		}
		rowOrg, err := p.scopeOrgID(ctx, s)
		if err != nil {
			return Meta{}, err
		}
		q := fmt.Sprintf(`insert into flutics.secrets(scope, workspace_id, user_id, name, kind, description, value_enc, byte_len, apps_may_use, created_by, updated_by, org_id)
			values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10,$11)
			on conflict (scope, (coalesce(workspace_id,'00000000-0000-0000-0000-000000000000'::uuid)),
				(coalesce(user_id,'00000000-0000-0000-0000-000000000000'::uuid)), name)
			do update set kind = case when excluded.kind != '' then excluded.kind else flutics.secrets.kind end,
				description = case when excluded.description != '' then excluded.description else flutics.secrets.description end,
				value_enc = excluded.value_enc, byte_len = excluded.byte_len, version = flutics.secrets.version + 1,
				apps_may_use = case when $12 then excluded.apps_may_use else flutics.secrets.apps_may_use end,
				updated_by = excluded.updated_by, updated_at = now()
			returning %s`, strings.TrimPrefix(metaSelect, "select "))
		row := p.DB.QueryRow(ctx, q, scope, ws, uid, name, kind, in.Description, enc, byteLen, apps, nullActor(in.ActorID), rowOrg, in.AppsMayUse != nil)
		return scanMeta(row)
	}

	desc := in.Description
	kind := in.Kind
	if kind == "" {
		kind = "generic"
	}
	q := fmt.Sprintf(`update flutics.secrets set
			kind = case when $5 != '' then $5 else kind end,
			description = case when $6 != '' then $6 else description end,
			apps_may_use = coalesce($7, apps_may_use),
			updated_by = $8, updated_at = now()
		where %s and name = $4
		returning %s`, wclause, strings.TrimPrefix(metaSelect, "select "))
	args := append(append(wargs, name), kind, desc, in.AppsMayUse, nullActor(in.ActorID))
	row := p.DB.QueryRow(ctx, q, args...)
	m, err := scanMeta(row)
	if err == pgx.ErrNoRows {
		return Meta{}, ErrNotFound
	}
	return m, err
}

// UpdateMeta changes description, kind, or apps_may_use without touching the encrypted value or version.
func (p *PG) UpdateMeta(ctx context.Context, s Scope, name string, in MetaPatchInput) (Meta, error) {
	if name == "" {
		return Meta{}, fmt.Errorf("name required")
	}
	if in.Kind == nil && in.Description == nil && in.AppsMayUse == nil {
		return Meta{}, ErrNoMetaUpdate
	}
	scope, ws, uid := scopeCols(s)
	wclause, wargs := whereScope(scope, ws, uid)
	var sets []string
	args := append([]any{}, wargs...)
	args = append(args, name)
	n := len(args) + 1
	if in.Kind != nil {
		sets = append(sets, fmt.Sprintf("kind = $%d", n))
		args = append(args, *in.Kind)
		n++
	}
	if in.Description != nil {
		sets = append(sets, fmt.Sprintf("description = $%d", n))
		args = append(args, *in.Description)
		n++
	}
	if in.AppsMayUse != nil {
		sets = append(sets, fmt.Sprintf("apps_may_use = $%d", n))
		args = append(args, *in.AppsMayUse)
		n++
	}
	sets = append(sets, fmt.Sprintf("updated_by = $%d", n))
	args = append(args, nullActor(in.ActorID))
	sets = append(sets, "updated_at = now()")
	nameIdx := len(wargs) + 1
	q := fmt.Sprintf(`update flutics.secrets set %s where %s and name = $%d returning %s`,
		strings.Join(sets, ", "), wclause, nameIdx, strings.TrimPrefix(metaSelect, "select "))
	row := p.DB.QueryRow(ctx, q, args...)
	m, err := scanMeta(row)
	if err == pgx.ErrNoRows {
		return Meta{}, ErrNotFound
	}
	return m, err
}

// Get returns the plaintext value (server-side only).
func (p *PG) Get(ctx context.Context, s Scope, name string) ([]byte, Meta, error) {
	scope, ws, uid := scopeCols(s)
	wclause, wargs := whereScope(scope, ws, uid)
	colSelect := strings.TrimPrefix(metaSelect, "select ")
	q := fmt.Sprintf(`select %s, value_enc from flutics.secrets where %s and name = $4`, colSelect, wclause)
	args := append(wargs, name)
	var enc []byte
	row := p.DB.QueryRow(ctx, q, args...)
	var m Meta
	var ws2, uid2, createdBy, updatedBy *string
	var lastUsed *time.Time
	err := row.Scan(&m.ID, &m.Scope.Kind, &ws2, &uid2, &m.Name, &m.Kind, &m.Description, &m.Version, &m.ByteLen,
		&m.AppsMayUse, &createdBy, &updatedBy, &m.CreatedAt, &m.UpdatedAt, &lastUsed, &enc)
	if err == pgx.ErrNoRows {
		return nil, Meta{}, ErrNotFound
	}
	if err != nil {
		return nil, Meta{}, err
	}
	if ws2 != nil {
		m.Scope.WorkspaceID = *ws2
	}
	if uid2 != nil {
		m.Scope.UserID = *uid2
	}
	if createdBy != nil {
		m.CreatedBy = *createdBy
	}
	if updatedBy != nil {
		m.UpdatedBy = *updatedBy
	}
	m.LastUsedAt = lastUsed
	plain, err := p.openValue(ctx, p.Ring(), s, name, enc)
	if err != nil {
		return nil, Meta{}, err
	}
	p.touchLastUsed(ctx, m.ID)
	return plain, m, nil
}

func (p *PG) touchLastUsed(ctx context.Context, id string) {
	p.lastUsedMu.Lock()
	if p.lastUsed == nil {
		p.lastUsed = map[string]time.Time{}
	}
	if t, ok := p.lastUsed[id]; ok && time.Since(t) < time.Minute {
		p.lastUsedMu.Unlock()
		return
	}
	p.lastUsed[id] = time.Now()
	p.lastUsedMu.Unlock()
	_, _ = p.DB.Exec(ctx, `update flutics.secrets set last_used_at = now() where id = $1`, id)
}

func nullActor(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// Delete removes a secret.
func (p *PG) Delete(ctx context.Context, s Scope, name string) error {
	scope, ws, uid := scopeCols(s)
	wclause, wargs := whereScope(scope, ws, uid)
	q := fmt.Sprintf(`delete from flutics.secrets where %s and name = $4`, wclause)
	tag, err := p.DB.Exec(ctx, q, append(wargs, name)...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// List returns metadata for secrets in a scope.
func (p *PG) List(ctx context.Context, s Scope) ([]Meta, error) {
	scope, ws, uid := scopeCols(s)
	wclause, wargs := whereScope(scope, ws, uid)
	q := fmt.Sprintf(`%s from flutics.secrets where %s order by name`, metaSelect, wclause)
	rows, err := p.DB.Query(ctx, q, wargs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Meta{}
	for rows.Next() {
		m, err := scanMeta(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Reseal re-encrypts all vault rows that need it.
func (p *PG) Reseal(ctx context.Context, tx pgx.Tx, ring auth.KeyRing) (int, error) {
	rows, err := tx.Query(ctx, `select id, scope, workspace_id, user_id, name, value_enc from flutics.secrets for update`)
	if err != nil {
		return 0, err
	}
	type row struct {
		id, scope, name string
		ws, uid         *string
		enc             []byte
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.scope, &r.ws, &r.uid, &r.name, &r.enc); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, r := range pending {
		if !ring.NeedsReseal(r.enc) {
			continue
		}
		sc := Scope{Kind: r.scope}
		if r.ws != nil {
			sc.WorkspaceID = *r.ws
		}
		if r.uid != nil {
			sc.UserID = *r.uid
		}
		plain, err := p.openValue(ctx, ring, sc, r.name, r.enc)
		if err != nil {
			return n, err
		}
		next, _, err := p.sealValue(ctx, ring.WithSealPrefixed(true), sc, r.name, plain)
		if err != nil {
			return n, err
		}
		if _, err := tx.Exec(ctx, `update flutics.secrets set value_enc = $2 where id = $1`, r.id, next); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
