package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
)

// ActionRunOpts optional settings for RunAction (idempotency).
type ActionRunOpts struct {
	IdempotencyKey string
}

var seqMaskRe = regexp.MustCompile(`\{0+\}`)

func identityHasGroup(id *Identity, slug string) bool {
	want := strings.ToLower(slug)
	for _, g := range id.Groups {
		if g == want {
			return true
		}
	}
	return false
}

func checkActionRequire(a *manifest.Action, id *Identity) error {
	if a == nil || a.Require == "" {
		return nil
	}
	if id == nil || !identityHasGroup(id, a.Require) {
		return errf(403, "missing required group %s", a.Require)
	}
	return nil
}

func checkQueryRequire(cq *manifest.CompiledQuery, id *Identity) error {
	if cq == nil || cq.Query == nil || cq.Query.Require == "" {
		return nil
	}
	if !identityHasGroup(id, cq.Query.Require) {
		return errf(403, "missing required group %s", cq.Query.Require)
	}
	return nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func hashActionArgs(args map[string]any) string {
	b, _ := json.Marshal(args)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *Service) checkIdempotency(ctx context.Context, appID, actionID, key, hash string) (*Result, bool, error) {
	if key == "" {
		return nil, false, nil
	}
	var status, storedHash string
	var result []byte
	err := s.DB.QueryRow(ctx, `select status, request_hash, result from flutics.action_runs
		where app_id = $1 and action_id = $2 and idempotency_key = $3`, appID, actionID, key).
		Scan(&status, &storedHash, &result)
	if noRows(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if storedHash != hash {
		return nil, false, errf(409, "idempotency key was already used with a different request body")
	}
	if status == "completed" && len(result) > 0 {
		var res Result
		if json.Unmarshal(result, &res) == nil {
			res.Replayed = true
			return &res, true, nil
		}
	}
	return nil, false, errf(409, "action is already in progress for this idempotency key")
}

func (s *Service) recordIdempotency(ctx context.Context, tx pgx.Tx, appID, actionID, key, hash string, res *Result, runErr error) error {
	if key == "" {
		return nil
	}
	status := "completed"
	var resultJSON, errJSON []byte
	if runErr != nil {
		status = "failed"
		if e, ok := AsError(runErr); ok {
			errJSON, _ = json.Marshal(e)
		} else {
			errJSON, _ = json.Marshal(map[string]string{"error": runErr.Error()})
		}
	} else if res != nil {
		resultJSON, _ = json.Marshal(res)
	}
	_, err := tx.Exec(ctx, `insert into flutics.action_runs (app_id, org_id, action_id, idempotency_key, request_hash, status, result, error)
		values ($1, (select a.org_id from flutics.apps a where a.id = $1), $2, $3, $4, $5, $6, $7)
		on conflict (app_id, action_id, idempotency_key) do update set status = excluded.status, result = excluded.result, error = excluded.error`,
		appID, actionID, key, hash, status, resultJSON, errJSON)
	return err
}

func (s *Service) execTransaction(ctx context.Context, rt *appRuntime, a *manifest.Action, args map[string]any, id *Identity, emit emitFn, idemKey string) (*Result, error) {
	ct := rt.C.Transactions[a.ID]
	if ct == nil {
		return nil, errf(500, "transaction action is not compiled")
	}
	argMap, binds, err := coerceActionArgs(a, args)
	if err != nil {
		return nil, err
	}
	stepVars := map[string]string{
		"now":   time.Now().UTC().Format(time.RFC3339Nano),
		"today": time.Now().UTC().Format("2006-01-02"),
	}
	seqDefs := map[string]manifest.Sequence{}
	for _, seq := range rt.M.Sequences {
		seqDefs[seq.Name] = seq
	}

	tx, err := s.beginSession(ctx, rt, id, false, s.effectiveActionLimits(ctx, rt.WorkspaceID, a.Limits, true))
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	for _, ca := range ct.Assertions {
		if err := runAssertion(ctx, tx, ca, argMap, binds); err != nil {
			return nil, err
		}
	}
	totalRows := 0
	for _, mu := range a.Mutations {
		n, err := s.runMutation(ctx, tx, rt, mu, argMap, binds, stepVars, seqDefs, id)
		if err != nil {
			return nil, err
		}
		totalRows += n
	}
	res := &Result{RowCount: totalRows}
	emitBinds := maps.Clone(binds)
	maps.Copy(emitBinds, stepVars)
	if err := s.writeEvents(ctx, tx, rt, a, emitBinds); err != nil {
		return nil, err
	}
	cached, err := s.cacheRows(ctx, tx, rt, a, emitBinds, id)
	if err != nil {
		return nil, err
	}
	correlationID := events.NewID()
	if a.Audit != nil {
		payload := resolvePayloadMap(a.Audit.Payload, binds, stepVars)
		actor := events.Actor{ID: id.UserID, Email: id.Email, Kind: "user"}
		if err := withServerRole(tx, func() error {
			_, err := s.emitTx(ctx, tx, rt.WorkspaceID, rt.AppID, rt.Slug, a.Audit.Event, actor, payload)
			return err
		}); err != nil {
			return nil, err
		}
	}
	emailAfterCommit := actionHasAfterCommitEmail(a)
	var emailSnap emailSendAuditSnap
	emailStarted := false
	if len(a.AfterCommit) > 0 {
		if err := withServerRole(tx, func() error {
			var err error
			if err = s.enqueueAfterCommitWebhooks(ctx, tx, rt, a, binds, stepVars, id, correlationID); err != nil {
				return err
			}
			emailStarted = true
			emailSnap, err = s.enqueueAfterCommitEmails(ctx, tx, rt, a, argMap, args, binds, stepVars, id, correlationID)
			return err
		}); err != nil {
			if emailStarted {
				s.auditAppEmailSend(ctx, rt, a.ID, id, emailSnap, err)
			}
			return nil, err
		}
	}
	if err := s.writeMessages(ctx, tx, rt, a, emitBinds); err != nil {
		return nil, err
	}
	afterCommit, err := emit(ctx, tx, res)
	if err != nil {
		return nil, err
	}
	if idemKey != "" {
		hash := hashActionArgs(args)
		if err := withServerRole(tx, func() error {
			return s.recordIdempotency(ctx, tx, rt.AppID, a.ID, idemKey, hash, res, nil)
		}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPgErr(err)
	}
	afterCommit()
	if emailAfterCommit {
		s.auditAppEmailSend(ctx, rt, a.ID, id, emailSnap, nil) // after commit: a rolled-back run must not audit "queued"
	}
	s.writeCache(ctx, rt, cached)
	for _, mu := range a.Mutations {
		switch mu.Kind {
		case "insert", "update", "delete", "merge":
			s.AuditActionMutation(ctx, rt.WorkspaceID, id.UserID, rt.AppID, rt.Slug, a.ID, mu.Table, "", columnNamesFromMutation(mu), "ok", 0, id)
		}
	}
	return res, nil
}

// withServerRole runs fn's statements as the server's role. They must be the
// platform's own SQL on its own tables: anything that reaches an app's tables
// can run the app's code.
func withServerRole(tx pgx.Tx, fn func() error) error {
	t, err := asAppTx(tx)
	if err != nil {
		return err
	}
	return t.asServer(fn)
}

// asOwner runs fn's statements, contained, as the role that owns the app's
// tables. Row-level policies do not filter it.
func asOwner(tx pgx.Tx, rt *appRuntime, fn func() error) error {
	t, err := asAppTx(tx)
	if err != nil {
		return err
	}
	return t.asRole(rt.Owner, fn)
}

func coerceActionArgs(a *manifest.Action, args map[string]any) (map[string]*manifest.Arg, map[string]string, error) {
	argMap := map[string]*manifest.Arg{}
	binds := map[string]string{}
	for _, ar := range a.Args {
		argMap[ar.Name] = ar
	}
	for k := range args {
		if argMap[k] == nil {
			return nil, nil, errf(400, "unknown argument %q", k)
		}
	}
	for _, ar := range a.Args {
		raw, present := args[ar.Name]
		if !present {
			if ar.Default != nil {
				raw = ar.Default
			} else if ar.Optional {
				continue
			} else {
				return nil, nil, errf(400, "argument %q is required", ar.Name)
			}
		}
		v, err := ar.Coerce(raw)
		if err != nil {
			return nil, nil, &Error{Status: 400, Msg: err.Error()}
		}
		if v != nil {
			binds[ar.Name] = *v
		}
	}
	return argMap, binds, nil
}

func runAssertion(ctx context.Context, tx pgx.Tx, ca *manifest.CompiledAssertion, argMap map[string]*manifest.Arg, binds map[string]string) error {
	params := []any{}
	for _, name := range ca.Params {
		ar := argMap[name]
		if ar == nil {
			return errf(500, "assertion parameter %q is not bound", name)
		}
		v, ok := binds[name]
		if !ok {
			if ar.Optional {
				params = append(params, nil)
				continue
			}
			return errf(400, "argument %q is required", name)
		}
		params = append(params, v)
	}
	row := tx.QueryRow(ctx, ca.SQL, params...)
	var okVal bool
	if err := row.Scan(&okVal); err != nil {
		if noRows(err) {
			return assertionFail(ca.Assertion, "no matching row")
		}
		return mapPgErr(err)
	}
	if !okVal {
		return assertionFail(ca.Assertion, "")
	}
	return nil
}

func assertionFail(a *manifest.Assertion, extra string) error {
	msg := a.Error.Message
	if extra != "" && !strings.Contains(msg, extra) {
		msg = msg + " (" + extra + ")"
	}
	return &Error{
		Status: 422,
		Code:   "unprocessable_entity",
		Msg:    msg,
		Detail: map[string]any{"code": a.Error.Code, "message": a.Error.Message, "assertion": a.ID},
	}
}

func (s *Service) runMutation(ctx context.Context, tx pgx.Tx, rt *appRuntime, mu *manifest.Mutation, argMap map[string]*manifest.Arg, binds, stepVars map[string]string, seqDefs map[string]manifest.Sequence, id *Identity) (int, error) {
	switch mu.Kind {
	case "sequence.next":
		def, ok := seqDefs[mu.Sequence]
		if !ok {
			return 0, errf(500, "sequence %q is not declared", mu.Sequence)
		}
		var val string
		if err := withServerRole(tx, func() error {
			v, err := s.nextSequence(ctx, tx, rt.WorkspaceID, &def)
			if err != nil {
				return err
			}
			val = v
			return nil
		}); err != nil {
			return 0, err
		}
		stepVars[mu.Into] = val
		return 0, nil
	case "transition":
		return s.runTransition(ctx, tx, rt, mu, binds, id)
	case "insert", "merge", "update", "delete":
		return s.runTableMutation(ctx, tx, rt, mu, argMap, binds, stepVars, id)
	default:
		return 0, errf(500, "unknown mutation kind %q", mu.Kind)
	}
}

func (s *Service) nextSequence(ctx context.Context, tx pgx.Tx, wsID string, def *manifest.Sequence) (string, error) {
	var n int64
	err := tx.QueryRow(ctx, `insert into flutics.sequences (workspace_id, name, counter, org_id)
		values ($1, $2, 1, (select w.org_id from flutics.workspaces w where w.id = $1))
		on conflict (workspace_id, name) do update set counter = flutics.sequences.counter + 1
		returning counter`, wsID, def.Name).Scan(&n)
	if err != nil {
		return "", err
	}
	return formatSequenceMask(def.Mask, n), nil
}

func formatSequenceMask(mask string, n int64) string {
	now := time.Now().UTC()
	out := strings.ReplaceAll(mask, "{yy}", fmt.Sprintf("%02d", now.Year()%100))
	out = strings.ReplaceAll(out, "{yyyy}", fmt.Sprintf("%04d", now.Year()))
	out = strings.ReplaceAll(out, "{mm}", fmt.Sprintf("%02d", now.Month()))
	out = strings.ReplaceAll(out, "{dd}", fmt.Sprintf("%02d", now.Day()))
	if m := seqMaskRe.FindString(mask); m != "" {
		width := len(m) - 2
		out = strings.Replace(out, m, fmt.Sprintf("%0*d", width, n), 1)
	}
	return out
}

// sessionValue resolves $user_id and $user_email to the signed-in identity, as column defaults do.
func sessionValue(v any, id *Identity) (string, bool) {
	switch v {
	case "$user_id":
		return id.UserID, true
	case "$user_email":
		return id.Email, true
	}
	return "", false
}

// mutationParam stores NULL, not an empty string, when $user_id has no signed-in user.
func mutationParam(v any, s string, id *Identity) any {
	if v == nil { // `column: null` clears the column
		return nil
	}
	if _, ok := sessionValue(v, id); ok && s == "" {
		return nil
	}
	return s
}

func (s *Service) runTableMutation(ctx context.Context, tx pgx.Tx, rt *appRuntime, mu *manifest.Mutation, argMap map[string]*manifest.Arg, binds, stepVars map[string]string, id *Identity) (int, error) {
	t := rt.M.Table(mu.Table)
	if t == nil {
		return 0, errf(500, "table %s missing", mu.Table)
	}
	if err := CheckTableAccess(id, t); err != nil {
		return 0, err
	}
	T := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(t.Name)
	colType := func(name string) string {
		if name == "id" {
			return "uuid"
		}
		if c := t.Column(name); c != nil {
			pt, _ := manifest.PGType(c.Type)
			return pt
		}
		return "text"
	}
	var resolve func(v any) (string, bool, error)
	resolve = func(v any) (string, bool, error) {
		switch x := v.(type) {
		case string:
			if s, ok := sessionValue(x, id); ok {
				return s, true, nil
			}
			if strings.HasPrefix(x, ":") {
				name := strings.TrimPrefix(x, ":")
				if sv, ok := stepVars[name]; ok {
					return sv, true, nil
				}
				if b, ok := binds[name]; ok {
					return b, true, nil
				}
				if ar := argMap[name]; ar != nil && ar.Optional {
					return "", false, nil
				}
				return "", false, errf(400, "unknown bind :%s", name)
			}
			return x, true, nil
		case map[string]any:
			if _, ok := x["increment"]; ok {
				return "", false, nil
			}
			if raw, ok := x["concat"]; ok {
				parts, err := concatParts(raw, resolve)
				if err != nil {
					return "", false, err
				}
				return parts, true, nil
			}
		}
		b, _ := json.Marshal(v)
		return strings.Trim(string(b), `"`), true, nil
	}
	setParams := []any{}
	phSet := func(col string, v any) (string, bool, error) {
		if m, ok := v.(map[string]any); ok {
			if inc, ok := m["increment"]; ok {
				setParams = append(setParams, inc)
				q := manifest.QuoteIdent(col)
				return fmt.Sprintf("%s = %s + ($%d::bigint)", q, q, len(setParams)), true, nil
			}
		}
		s, ok, err := resolve(v)
		if err != nil {
			return "", false, err
		}
		if !ok {
			// Optional action arg omitted (e.g. null sprint_id): leave column unchanged.
			return "", false, nil
		}
		setParams = append(setParams, mutationParam(v, s, id))
		return fmt.Sprintf("%s = ($%d::text)::%s", manifest.QuoteIdent(col), len(setParams), colType(col)), true, nil
	}
	switch mu.Kind {
	case "insert":
		if err := s.enforceRowsPerTable(ctx, rt, mu.Table); err != nil {
			return 0, err
		}
		cols, vals := []string{}, []string{}
		keys := make([]string, 0, len(mu.Args))
		for k := range mu.Args {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		params := []any{}
		phIns := func(col string, v any) (string, bool, error) {
			s, ok, err := resolve(v)
			if err != nil {
				return "", false, err
			}
			if !ok {
				return "", false, nil
			}
			params = append(params, mutationParam(v, s, id))
			return fmt.Sprintf("($%d::text)::%s", len(params), colType(col)), true, nil
		}
		for _, k := range keys {
			v := mu.Args[k]
			if s, ok := v.(string); ok && strings.HasPrefix(s, ":") {
				name := strings.TrimPrefix(s, ":")
				if _, inBinds := binds[name]; !inBinds {
					if _, inStep := stepVars[name]; !inStep {
						if ar := argMap[name]; ar != nil && ar.Optional {
							continue
						}
					}
				}
			}
			expr, include, err := phIns(k, v)
			if err != nil {
				return 0, err
			}
			if !include {
				continue
			}
			cols = append(cols, manifest.QuoteIdent(k))
			vals = append(vals, expr)
		}
		ret := ""
		if identityMaySelectInsertedRows(id, t) || mu.Into != "" {
			ret = " returning *"
		}
		sql := fmt.Sprintf("insert into %s (%s) values (%s)%s", T, strings.Join(cols, ", "), strings.Join(vals, ", "), ret)
		if ret == "" {
			tag, err := tx.Exec(ctx, sql, params...)
			if err != nil {
				return 0, mapPgErr(err)
			}
			if tag.RowsAffected() == 0 {
				return 0, errf(500, "insert did not affect any rows")
			}
			s.bumpCachedTableRows(rt.AppID, mu.Table, 1)
			return 1, nil
		}
		rows, err := tx.Query(ctx, sql, params...)
		if err != nil {
			return 0, mapPgErr(err)
		}
		r, err := collect(rows, 1000, s.Cfg.MaxResultBytes, true)
		if err != nil {
			return 0, mapPgErr(err)
		}
		if len(r.Rows) > 0 {
			applyMutationCapture(mu, r.Rows[0], stepVars)
		}
		if mu.Into != "" {
			if r.RowCount != 1 {
				return 0, errf(500, "insert mutation with into expected exactly one row, got %d", r.RowCount)
			}
			idVal := r.Rows[0]["id"]
			idStr, ok := idVal.(string)
			if !ok || idStr == "" {
				return 0, errf(500, "insert mutation with into requires returning id")
			}
			stepVars[mu.Into] = idStr
		}
		s.bumpCachedTableRows(rt.AppID, mu.Table, int64(r.RowCount))
		return r.RowCount, nil
	case "merge":
		// ponytail: merge mutation uses update-then-insert like single merge_data
		return 0, errf(501, "transaction merge mutation not implemented yet; use update + insert")
	case "update":
		set := []string{}
		setKeys := make([]string, 0, len(mu.Set))
		for k := range mu.Set {
			setKeys = append(setKeys, k)
		}
		sort.Strings(setKeys)
		for _, k := range setKeys {
			expr, include, err := phSet(k, mu.Set[k])
			if err != nil {
				return 0, err
			}
			if !include {
				continue
			}
			set = append(set, expr)
		}
		if len(set) == 0 {
			return 0, errf(400, "nothing to update")
		}
		whereSQL, wparams, err := rewriteWhere(mu.Where, argMap, binds, stepVars)
		if err != nil {
			return 0, err
		}
		whereSQL = bumpParamNumbers(whereSQL, len(setParams))
		params := append(setParams, wparams...)
		sql := fmt.Sprintf("update %s set %s where %s returning *", T, strings.Join(set, ", "), whereSQL)
		rows, err := tx.Query(ctx, sql, params...)
		if err != nil {
			return 0, mapPgErr(err)
		}
		r, err := collect(rows, 1000, s.Cfg.MaxResultBytes, true)
		if err != nil {
			return 0, mapPgErr(err)
		}
		if r.RowCount == 0 && !mu.Optional {
			if err := s.refuseZeroRows(ctx, tx, rt, mu.Table, whereSQL, wparams); err != nil {
				return 0, err
			}
		}
		if len(r.Rows) > 0 {
			applyMutationCapture(mu, r.Rows[0], stepVars)
		}
		return r.RowCount, nil
	case "delete":
		whereSQL, wparams, err := rewriteWhere(mu.Where, argMap, binds, stepVars)
		if err != nil {
			return 0, err
		}
		params := wparams
		// A real DELETE: the DELETE policy authorizes it, and the soft-delete
		// trigger archives the row instead of removing it.
		sql := fmt.Sprintf("delete from %s where (%s) and deleted_at is null returning id", T, whereSQL)
		rows, err := tx.Query(ctx, sql, params...)
		if err != nil {
			return 0, mapPgErr(err)
		}
		r, err := collect(rows, 1000, s.Cfg.MaxResultBytes, true)
		if err != nil {
			return 0, mapPgErr(err)
		}
		if r.RowCount == 0 && !mu.Optional {
			// The trigger cancelled the physical delete, so a successful archive
			// reports zero rows; count it as the deletion the caller asked for.
			archived, err := s.resolveDeleteMiss(ctx, tx, rt, mu.Table, whereSQL, wparams, id.UserID)
			if err != nil {
				return 0, err
			}
			if archived {
				return 1, nil
			}
		}
		return r.RowCount, nil
	default:
		return 0, errf(500, "unsupported mutation")
	}
}

func concatParts(raw any, resolve func(v any) (string, bool, error)) (string, error) {
	list, ok := raw.([]any)
	if !ok {
		return "", errf(400, "concat expects a list")
	}
	var b strings.Builder
	for _, p := range list {
		s, ok, err := resolve(p)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", errf(400, "invalid concat segment")
		}
		b.WriteString(s)
	}
	return b.String(), nil
}

func applyMutationCapture(mu *manifest.Mutation, row map[string]any, stepVars map[string]string) {
	for varName, col := range mu.Capture {
		if v, ok := row[col]; ok && v != nil {
			stepVars[varName] = fmt.Sprint(v)
		}
	}
}

func bumpParamNumbers(sql string, off int) string {
	if off == 0 {
		return sql
	}
	re := regexp.MustCompile(`\$(\d+)`)
	return re.ReplaceAllStringFunc(sql, func(m string) string {
		n, _ := strconv.Atoi(m[1:])
		return fmt.Sprintf("$%d", n+off)
	})
}

func rewriteWhere(where string, argMap map[string]*manifest.Arg, binds, stepVars map[string]string) (string, []any, error) {
	typeOf := func(name string) string {
		if stepVars[name] != "" {
			if name == "now" {
				return "timestamptz"
			}
			if name == "today" {
				return "date"
			}
			return "text"
		}
		if ar := argMap[name]; ar != nil {
			return manifest.ArgPGType(ar.Type)
		}
		return "text"
	}
	rw, err := manifest.RewritePlaceholders(where, typeOf)
	if err != nil {
		return "", nil, err
	}
	params := []any{}
	for _, name := range rw.Names {
		if sv, ok := stepVars[name]; ok {
			params = append(params, sv)
			continue
		}
		if b, ok := binds[name]; ok {
			params = append(params, b)
			continue
		}
		return "", nil, errf(400, "bind :%s is not set", name)
	}
	return rw.SQL, params, nil
}

func resolvePayloadMap(payload map[string]any, binds, stepVars map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range payload {
		if s, ok := v.(string); ok && strings.HasPrefix(s, ":") {
			name := strings.TrimPrefix(s, ":")
			if sv, ok := stepVars[name]; ok {
				out[k] = sv
				continue
			}
			if b, ok := binds[name]; ok {
				out[k] = b
				continue
			}
		}
		out[k] = v
	}
	return out
}
