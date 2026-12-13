package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/flutics/flutics/internal/cell"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/cpintegrations"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5"
)

// metaProvider is the connections broker provider for Instagram DMs.
const metaProvider = "meta"

// metaAppPermission lets an app send through the broker. The app still needs
// its user to hold apps:execute.
const metaAppPermission = manifest.PermissionIntegrationsSend

// integrationsClient returns the control-plane broker client, or nil when this
// server is not a cell configured to call it.
func (s *Server) integrationsClient() *cpintegrations.Client {
	cfg := s.Svc.Cfg.Cell
	if !cfg.Mode || cfg.BaseDomain == "" || cfg.CPIssuer == "" || s.cpOrgOrigin() == "" {
		return nil
	}
	key, kid, err := s.billingSigningKey()
	if err != nil {
		return nil
	}
	return &cpintegrations.Client{Origin: s.cpOrgOrigin(), Audience: cfg.CPIssuer, CellID: kid, Key: key}
}

// handleMetaEvent delivers one verified broker event to every installed app of
// the org that declares the meta integration. It is idempotent on the broker
// delivery id: the id is recorded only after the action succeeds, so a crash or
// a failed action is retried instead of being marked delivered.
func (s *Server) handleMetaEvent(ctx context.Context, orgID org.ID, d cell.IntegrationDelivery) error {
	if d.Provider != metaProvider {
		return nil
	}
	rows, err := s.Svc.DB.Query(ctx, `select a.id::text, v.manifest from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id
		where a.org_id = $1 order by a.id`, orgID.String())
	if err != nil {
		return err
	}
	defer rows.Close()
	type target struct{ appID, action string }
	var targets []target
	for rows.Next() {
		var appID string
		var raw []byte
		if err := rows.Scan(&appID, &raw); err != nil {
			return err
		}
		m, err := manifest.FromJSON(raw)
		if err != nil {
			continue
		}
		if in := m.Integration(metaProvider); in != nil && in.Action != "" {
			targets = append(targets, target{appID, in.Action})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if len(targets) == 0 {
		return nil
	}
	args := map[string]any{"account_id": d.AccountID, "delivery_id": d.DeliveryID, "event": json.RawMessage(d.Event)}
	for _, t := range targets {
		var done bool
		if err := s.Svc.DB.QueryRow(ctx, `select exists(select 1 from flutics.integration_events
			where org_id = $1 and app_id = $2 and provider = $3 and delivery_id = $4)`,
			orgID.String(), t.appID, d.Provider, d.DeliveryID).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		if _, err := s.Svc.RunAction(ctx, t.appID, t.action, args, core.HookIdentity(), nil); err != nil {
			return err
		}
		if _, err := s.Svc.DB.Exec(ctx, `insert into flutics.integration_events (org_id, app_id, provider, delivery_id)
			values ($1,$2,$3,$4) on conflict do nothing`, orgID.String(), t.appID, d.Provider, d.DeliveryID); err != nil {
			return err
		}
	}
	// The control plane retries for at most 36 hours; keep a week of ids.
	_, _ = s.Svc.DB.Exec(ctx, `delete from flutics.integration_events
		where org_id = $1 and at < now() - interval '7 days'`, orgID.String())
	return nil
}

var metaID = regexp.MustCompile(`^[0-9]{1,32}$`)

type metaMessage struct {
	AccountID   string `json:"account_id"`
	RecipientID string `json:"recipient_id"`
	Text        string `json:"text"`
}

// metaCall is one authorized app request to the Meta broker.
type metaCall struct {
	app    *core.AppRef
	orgID  org.ID
	who    cpintegrations.Caller
	broker *cpintegrations.Client
}

// metaApp authorizes an app-token request: the user holds apps:execute (a share
// is not enough for an external side effect), the app declares the
// integrations:send permission, and this server can reach the broker. With
// admin set the user must also administer the organization, because a
// connection belongs to the whole org.
func (s *Server) metaApp(c *Ctx, admin bool) (*metaCall, error) {
	a, err := s.appCallerAction(c, true)
	if err != nil {
		return nil, err
	}
	ctx := c.R.Context()
	perms, err := rbac.Effective(ctx, s.Svc.DB, c.P.UserID, a.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if !perms.Has(rbac.AppsExecute) {
		return nil, &core.Error{Status: 403, Msg: "missing permission " + rbac.AppsExecute}
	}
	var raw []byte
	if err := s.Svc.DB.QueryRow(ctx, `select v.manifest from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id where a.id = $1`, a.ID).Scan(&raw); err != nil {
		return nil, err
	}
	m, err := manifest.FromJSON(raw)
	if err != nil {
		return nil, err
	}
	if !m.HasPermission(metaAppPermission) {
		return nil, &core.Error{Status: 403, Msg: "app does not declare the " + metaAppPermission + " permission"}
	}
	mc := &metaCall{app: a, broker: s.integrationsClient()}
	if mc.broker == nil {
		return nil, &core.Error{Status: 404, Msg: "the Meta integration is not available on this server"}
	}
	if mc.orgID, err = s.Svc.OrgID(ctx); err != nil {
		return nil, err
	}
	if mc.who, err = s.brokerCaller(ctx, mc.orgID, c.P.UserID); err != nil {
		return nil, err
	}
	if admin {
		ok, err := s.Deploys().OrgAdmin(ctx, mc.orgID, c.P.UserID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, &core.Error{Status: 403, Msg: "only an organization administrator can manage Meta connections"}
		}
	}
	return mc, nil
}

// metaBrokerError maps a broker refusal to the app-facing error.
func metaBrokerError(ctx context.Context, err error) error {
	var refused *cpintegrations.Error
	if errors.As(err, &refused) {
		switch refused.Code {
		case "invalid_message", "invalid_request":
			return &core.Error{Status: 422, Msg: "Meta rejected the request as invalid"}
		case "not_found":
			return &core.Error{Status: 404, Msg: "the Meta account is not connected to this organization"}
		case "provider_rejected":
			return &core.Error{Status: 422, Msg: "Meta rejected the message"}
		case "reconnect_required":
			return &core.Error{Status: 502, Msg: "the Meta account must be reconnected"}
		case "delivery_unknown":
			return &core.Error{Status: 502, Msg: "Meta delivery is unknown; do not retry automatically"}
		}
	}
	slog.ErrorContext(ctx, "meta broker", "err", err)
	return &core.Error{Status: 502, Msg: "the control plane could not complete the Meta request"}
}

// metaOwns reports whether the account is bound to this call's workspace.
func (s *Server) metaOwns(ctx context.Context, mc *metaCall, accountID string) (bool, error) {
	var ok bool
	err := s.Svc.DB.QueryRow(ctx, `select exists(select 1 from flutics.meta_accounts
		where org_id = $1 and account_id = $2 and workspace_id = $3)`,
		mc.orgID.String(), accountID, mc.app.WorkspaceID).Scan(&ok)
	return ok, err
}

// metaSend posts one DM through the broker for an app that declares
// integrations:send, from an account bound to the app's workspace. The app
// never sees a Meta token.
func (s *Server) metaSend(c *Ctx) error {
	mc, err := s.metaApp(c, false)
	if err != nil {
		return err
	}
	ctx := c.R.Context()
	var in metaMessage
	if err := c.Bind(&in); err != nil {
		return err
	}
	if !metaID.MatchString(in.AccountID) || !metaID.MatchString(in.RecipientID) ||
		strings.TrimSpace(in.Text) == "" || len(in.Text) > 1000 {
		return &core.Error{Status: 422, Msg: "account_id and recipient_id must be numeric ids and text 1-1000 bytes"}
	}
	if ok, err := s.metaOwns(ctx, mc, in.AccountID); err != nil {
		return err
	} else if !ok {
		return &core.Error{Status: 404, Msg: "the Meta account is not connected to this workspace"}
	}
	var out struct {
		MessageID string `json:"message_id"`
	}
	if err := mc.broker.Do(ctx, mc.who, cpintegrations.PermSend, "POST", metaProvider, "messages", in, &out); err != nil {
		return metaBrokerError(ctx, err)
	}
	return c.OK(out)
}

type metaAccount struct {
	AccountID string `json:"account_id"`
	Name      string `json:"name"`
}

// metaBrokerAccounts lists the org's accounts at the broker. Only account_id and
// name are decoded, so nothing else the broker returns can reach an app.
func metaBrokerAccounts(ctx context.Context, mc *metaCall) ([]metaAccount, error) {
	var out struct {
		Connections []metaAccount `json:"connections"`
	}
	if err := mc.broker.Do(ctx, mc.who, cpintegrations.PermManage, "GET", metaProvider, "connections", nil, &out); err != nil {
		return nil, metaBrokerError(ctx, err)
	}
	return out.Connections, nil
}

// metaConnect starts the broker's OAuth flow. The account id is unknown until
// the flow ends, so the workspace is recorded as connecting; metaConnections
// binds the new account to it.
func (s *Server) metaConnect(c *Ctx) error {
	mc, err := s.metaApp(c, true)
	if err != nil {
		return err
	}
	ctx := c.R.Context()
	// Accounts that exist now can never be claimed by this flow.
	before, err := metaBrokerAccounts(ctx, mc)
	if err != nil {
		return err
	}
	known := []string{}
	for _, b := range before {
		known = append(known, b.AccountID)
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := mc.broker.Do(ctx, mc.who, cpintegrations.PermManage, "POST", metaProvider, "connect", map[string]any{}, &out); err != nil {
		return metaBrokerError(ctx, err)
	}
	if u, err := url.Parse(out.URL); err != nil || u.Scheme != "https" || u.Host == "" {
		return &core.Error{Status: 502, Msg: "the control plane returned an invalid connect link"}
	}
	if _, err := s.Svc.DB.Exec(ctx, `insert into flutics.meta_connects (org_id, workspace_id, known) values ($1,$2,$3)
		on conflict (org_id, workspace_id) do update set known = excluded.known, at = now()`, mc.orgID.String(), mc.app.WorkspaceID, known); err != nil {
		return err
	}
	s.Svc.Audit(ctx, mc.app.WorkspaceID, c.P.UserID, "", "meta.connect.start", mc.app.Slug, nil)
	return c.OK(map[string]string{"url": out.URL})
}

// metaConnections lists the workspace's accounts. An account that appeared at
// the broker after this workspace started a connect (within the last hour), and
// that no workspace owns, is bound to this workspace.
func (s *Server) metaConnections(c *Ctx) error {
	mc, err := s.metaApp(c, true)
	if err != nil {
		return err
	}
	ctx := c.R.Context()
	brokered, err := metaBrokerAccounts(ctx, mc)
	if err != nil {
		return err
	}
	var known []string
	err = s.Svc.DB.QueryRow(ctx, `select known from flutics.meta_connects
		where org_id = $1 and workspace_id = $2 and at > now() - interval '1 hour'`,
		mc.orgID.String(), mc.app.WorkspaceID).Scan(&known)
	connecting := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	accounts := []metaAccount{}
	for _, b := range brokered {
		if !metaID.MatchString(b.AccountID) {
			continue
		}
		if connecting && !slices.Contains(known, b.AccountID) {
			if _, err := s.Svc.DB.Exec(ctx, `insert into flutics.meta_accounts (org_id, account_id, workspace_id)
				values ($1,$2,$3) on conflict do nothing`, mc.orgID.String(), b.AccountID, mc.app.WorkspaceID); err != nil {
				return err
			}
		}
		ok, err := s.metaOwns(ctx, mc, b.AccountID)
		if err != nil {
			return err
		}
		if ok {
			accounts = append(accounts, metaAccount{b.AccountID, b.Name})
		}
	}
	return c.OK(map[string]any{"connections": accounts})
}

// metaDisconnect removes one of the workspace's accounts at the broker.
func (s *Server) metaDisconnect(c *Ctx) error {
	mc, err := s.metaApp(c, true)
	if err != nil {
		return err
	}
	ctx := c.R.Context()
	var in struct {
		AccountID string `json:"account_id"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if !metaID.MatchString(in.AccountID) {
		return &core.Error{Status: 422, Msg: "account_id must be a numeric id"}
	}
	// An account no workspace owns (connected before bindings existed) can be
	// disconnected so it can be connected again; another workspace's cannot.
	var other bool
	if err := s.Svc.DB.QueryRow(ctx, `select exists(select 1 from flutics.meta_accounts
		where org_id = $1 and account_id = $2 and workspace_id <> $3)`,
		mc.orgID.String(), in.AccountID, mc.app.WorkspaceID).Scan(&other); err != nil {
		return err
	}
	if other {
		return &core.Error{Status: 404, Msg: "the Meta account is not connected to this workspace"}
	}
	if err := mc.broker.Do(ctx, mc.who, cpintegrations.PermManage, "POST", metaProvider, "disconnect", in, nil); err != nil {
		return metaBrokerError(ctx, err)
	}
	if _, err := s.Svc.DB.Exec(ctx, `delete from flutics.meta_accounts where org_id = $1 and account_id = $2`,
		mc.orgID.String(), in.AccountID); err != nil {
		return err
	}
	// A listing right after must not rebind the account.
	if _, err := s.Svc.DB.Exec(ctx, `delete from flutics.meta_connects where org_id = $1 and workspace_id = $2`,
		mc.orgID.String(), mc.app.WorkspaceID); err != nil {
		return err
	}
	s.Svc.Audit(ctx, mc.app.WorkspaceID, c.P.UserID, "", "meta.disconnect", in.AccountID, nil)
	return c.OK(map[string]bool{"ok": true})
}

// brokerCaller fills the org and user an assertion is made for.
func (s *Server) brokerCaller(ctx context.Context, orgID org.ID, userID string) (cpintegrations.Caller, error) {
	who := cpintegrations.Caller{OrgID: orgID.String(), UserID: userID}
	if err := s.Svc.DB.QueryRow(ctx, `select slug from flutics.orgs where id = $1`, orgID.String()).Scan(&who.OrgSlug); err != nil {
		return who, err
	}
	if err := s.Svc.DB.QueryRow(ctx, `select email from flutics.users where id = $1`, userID).Scan(&who.Email); err != nil {
		return who, err
	}
	who.Issuer = "https://" + who.OrgSlug + "." + s.Svc.Cfg.Cell.BaseDomain
	return who, nil
}
