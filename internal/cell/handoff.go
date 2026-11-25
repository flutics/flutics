package cell

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const handoffHTML = `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>Flutics</title></head><body>
<p>Signing in…</p>
<noscript>Enable JavaScript to finish signing in.</noscript>
<form id="f" method="post" action="/_cell/v1/session/handoff"><input type="hidden" name="t" id="t"></form>
<script>
var h=location.hash; if(h.startsWith("#t=")){document.getElementById("t").value=decodeURIComponent(h.slice(3));document.getElementById("f").submit();}
</script></body></html>`

func (a *Admin) handoffPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	slog.InfoContext(r.Context(), "cell handoff", "step", "bridge_page", "host", r.Host)
	_, _ = fmt.Fprint(w, handoffHTML)
}

func (a *Admin) handoffPost(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimSpace(r.FormValue("t"))
	if tok == "" {
		handoffReject(r, "missing_token")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	cfg := a.Svc.Cfg.Cell
	keys, err := parseCPPublicKeys(cfg.CPPublicKeysJSON)
	if err != nil || len(keys) == 0 {
		handoffReject(r, "cp_keys")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	host := stripHandoffPort(r.Host)
	base := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(cfg.BaseDomain), "."))
	slugStr, ok := strings.CutSuffix(host, "."+base)
	if !ok || slugStr == "" || strings.Contains(slugStr, ".") {
		handoffReject(r, "host_slug", "host", host)
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	aud := "https://" + host
	claims, err := verifyHandoffJWS(tok, keys, cfg.CPIssuer, aud, time.Now())
	if err != nil {
		handoffReject(r, "jws_verify", "detail", err.Error())
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	if claims.Org != slugStr {
		handoffReject(r, "org_host_mismatch", "claim_org", claims.Org, "host_slug", slugStr)
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	slug, err := org.ParseSlug(claims.Org)
	if err != nil {
		handoffReject(r, "org_slug_invalid")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	o, err := a.Svc.LookupOrgBySlug(org.WithSystem(r.Context()), slug)
	if err != nil || o.Status != org.StatusActive {
		handoffReject(r, "org_inactive")
		writeErr(w, 403, ErrOrgSuspended)
		return
	}
	if o.ID.String() != claims.OrgID {
		handoffReject(r, "org_id_mismatch")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	sysCtx := org.WithSystem(r.Context())
	tenantCtx := org.WithContext(r.Context(), o.ID)
	var exp time.Time
	if _, err := a.Svc.DB.Exec(sysCtx, `delete from flutics.session_handoff_jti where exp < now()`); err != nil {
		handoffReject(r, "jti_cleanup")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	jti, err := uuid.Parse(claims.Jti)
	if err != nil {
		handoffReject(r, "jti_invalid")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	exp = time.Unix(claims.Exp, 0).UTC()
	var used uuid.UUID
	err = a.Svc.DB.QueryRow(sysCtx, `insert into flutics.session_handoff_jti (jti, exp) values ($1,$2)
		on conflict do nothing returning jti`, jti, exp).Scan(&used)
	if err != nil {
		if err == pgx.ErrNoRows {
			handoffReject(r, "jti_replay")
			writeErr(w, 401, ErrUnauthorized)
			return
		}
		handoffReject(r, "jti_store")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	uid, err := a.Svc.UpsertCellUser(tenantCtx, claims.Email, claims.Sub, claims.OrgRole, o.ID)
	if err != nil {
		handoffReject(r, "upsert_user")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	if err := rbac.EnsureBuiltins(tenantCtx, a.Svc.DB); err != nil {
		handoffReject(r, "builtin_roles")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	if err := a.Svc.EnsureDefaultWorkspace(tenantCtx, o.ID, uid); err != nil {
		handoffReject(r, "default_workspace")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	tenantCtx = core.WithRequestOrg(tenantCtx, &core.RequestOrg{Org: *o})
	raw, sess, err := a.Svc.CreateSession(tenantCtx, uid, clientIP(r), r.UserAgent())
	if err != nil {
		handoffReject(r, "create_session")
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	setHandoffCookie(w, r, a.Svc.Cfg, raw, sess.ExpiresAt)
	loc := "/"
	if p, ok := SafeReturnPath(claims.Return); ok {
		loc = p
	}
	slog.InfoContext(r.Context(), "cell handoff", "step", "session_ok", "org", slugStr, "redirect", loc, "secure_cookie", handoffCookieSecure(r, a.Svc.Cfg))
	w.Header().Set("Location", loc)
	w.WriteHeader(http.StatusSeeOther)
}

func handoffReject(r *http.Request, reason string, attrs ...any) {
	args := []any{"step", "rejected", "reason", reason}
	args = append(args, attrs...)
	slog.InfoContext(r.Context(), "cell handoff", args...)
}

func clientIP(r *http.Request) string {
	return r.RemoteAddr
}

func stripHandoffPort(host string) string {
	h, _, err := net.SplitHostPort(strings.TrimSpace(host))
	if err != nil {
		return strings.ToLower(strings.TrimSpace(host))
	}
	return strings.ToLower(h)
}

func handoffCookieSecure(r *http.Request, cfg config.Config) bool {
	if cfg.InsecureCookies {
		return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	}
	return true
}

func setHandoffCookie(w http.ResponseWriter, r *http.Request, cfg config.Config, val string, exp time.Time) {
	secure := handoffCookieSecure(r, cfg)
	http.SetCookie(w, &http.Cookie{
		Name: "flutics_session", Value: val, Path: "/", HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteLaxMode, Expires: exp,
	})
}
