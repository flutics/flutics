package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"

	"github.com/flutics/flutics/internal/cell"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/cpintegrations"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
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

// metaSend posts one DM through the broker for an app that declares
// integrations:send. The app never sees a Meta token.
func (s *Server) metaSend(c *Ctx) error {
	a, err := s.appCallerAction(c, true)
	if err != nil {
		return err
	}
	ctx := c.R.Context()
	perms, err := rbac.Effective(ctx, s.Svc.DB, c.P.UserID, a.WorkspaceID)
	if err != nil {
		return err
	}
	// A share lets someone use the app, but sending an external message is an
	// operator action; require the workspace permission itself.
	if !perms.Has(rbac.AppsExecute) {
		return &core.Error{Status: 403, Msg: "missing permission " + rbac.AppsExecute}
	}
	var raw []byte
	if err := s.Svc.DB.QueryRow(ctx, `select v.manifest from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id where a.id = $1`, a.ID).Scan(&raw); err != nil {
		return err
	}
	m, err := manifest.FromJSON(raw)
	if err != nil {
		return err
	}
	if !m.HasPermission(metaAppPermission) {
		return &core.Error{Status: 403, Msg: "app does not declare the " + metaAppPermission + " permission"}
	}
	var in metaMessage
	if err := c.Bind(&in); err != nil {
		return err
	}
	if !metaID.MatchString(in.AccountID) || !metaID.MatchString(in.RecipientID) ||
		strings.TrimSpace(in.Text) == "" || len(in.Text) > 1000 {
		return &core.Error{Status: 422, Msg: "account_id and recipient_id must be numeric ids and text 1-1000 bytes"}
	}
	broker := s.integrationsClient()
	if broker == nil {
		return &core.Error{Status: 404, Msg: "the Meta integration is not available on this server"}
	}
	orgID, err := s.Svc.OrgID(ctx)
	if err != nil {
		return err
	}
	who, err := s.brokerCaller(ctx, orgID, c.P.UserID)
	if err != nil {
		return err
	}
	var out struct {
		MessageID string `json:"message_id"`
	}
	err = broker.Do(ctx, who, cpintegrations.PermSend, "POST", metaProvider, "messages", in, &out)
	if err != nil {
		var refused *cpintegrations.Error
		if errors.As(err, &refused) {
			switch refused.Code {
			case "invalid_message", "invalid_request":
				return &core.Error{Status: 422, Msg: "Meta rejected the message as invalid"}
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
		slog.ErrorContext(ctx, "meta broker send", "err", err)
		return &core.Error{Status: 502, Msg: "the control plane could not send the Meta message"}
	}
	return c.OK(out)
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
