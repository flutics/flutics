package cell

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const handoffHTML = `<!DOCTYPE html><html><body>
<form id="f" method="post" action="/_cell/v1/session/handoff"><input type="hidden" name="t" id="t"></form>
<script>
var h=location.hash; if(h.startsWith("#t=")){document.getElementById("t").value=decodeURIComponent(h.slice(3));document.getElementById("f").submit();}
</script></body></html>`

func (a *Admin) handoffPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprint(w, handoffHTML)
}

func (a *Admin) handoffPost(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimSpace(r.FormValue("t"))
	if tok == "" {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	cfg := a.Svc.Cfg.Cell
	keys, err := parseCPPublicKeys(cfg.CPPublicKeysJSON)
	if err != nil || len(keys) == 0 {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	host := stripHandoffPort(r.Host)
	base := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(cfg.BaseDomain), "."))
	slugStr, ok := strings.CutSuffix(host, "."+base)
	if !ok || slugStr == "" || strings.Contains(slugStr, ".") {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	aud := "https://" + host
	claims, err := verifyHandoffJWS(tok, keys, cfg.CPIssuer, aud, time.Now())
	if err != nil {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	if claims.Org != slugStr {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	slug, err := org.ParseSlug(claims.Org)
	if err != nil {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	o, err := a.Svc.LookupOrgBySlug(org.WithSystem(r.Context()), slug)
	if err != nil || o.Status != org.StatusActive {
		writeErr(w, 403, ErrOrgSuspended)
		return
	}
	if o.ID.String() != claims.OrgID {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	sysCtx := org.WithSystem(r.Context())
	tenantCtx := org.WithContext(r.Context(), o.ID)
	var exp time.Time
	if _, err := a.Svc.DB.Exec(sysCtx, `delete from flutics.session_handoff_jti where exp < now()`); err != nil {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	jti, err := uuid.Parse(claims.Jti)
	if err != nil {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	exp = time.Unix(claims.Exp, 0).UTC()
	var used uuid.UUID
	err = a.Svc.DB.QueryRow(sysCtx, `insert into flutics.session_handoff_jti (jti, exp) values ($1,$2)
		on conflict do nothing returning jti`, jti, exp).Scan(&used)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(w, 401, ErrUnauthorized)
			return
		}
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	uid, err := a.Svc.UpsertCellUser(tenantCtx, claims.Email, claims.Sub, claims.OrgRole, o.ID)
	if err != nil {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	if err := a.Svc.EnsureDefaultWorkspace(tenantCtx, o.ID, uid); err != nil {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	tenantCtx = core.WithRequestOrg(tenantCtx, &core.RequestOrg{Org: *o})
	raw, sess, err := a.Svc.CreateSession(tenantCtx, uid, clientIP(r), r.UserAgent())
	if err != nil {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	setHandoffCookie(w, a.Svc.Cfg, raw, sess.ExpiresAt)
	w.Header().Set("Location", "/")
	w.WriteHeader(http.StatusSeeOther)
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

func setHandoffCookie(w http.ResponseWriter, cfg config.Config, val string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: "flutics_session", Value: val, Path: "/", HttpOnly: true,
		Secure: !cfg.InsecureCookies, SameSite: http.SameSiteLaxMode, Expires: exp,
	})
}
