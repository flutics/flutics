package server

import (
	"strings"
	"time"

	"github.com/allanbr/meadow/internal/core"
)

// tokenAppAllowed enforces app:<slug> scopes on personal access tokens: a
// token that names apps may only call queries and actions of those apps.
func tokenAppAllowed(p *Principal, slug string) error {
	if p == nil || p.Token == nil {
		return nil
	}
	scoped := false
	for _, sc := range p.Token.Scopes {
		if a, ok := strings.CutPrefix(sc, "app:"); ok {
			scoped = true
			if a == slug {
				return nil
			}
		}
	}
	if scoped {
		return &core.Error{Status: 403, Msg: "token is not valid for app " + slug}
	}
	return nil
}

func (s *Server) listEvents(c *Ctx) error {
	q := c.R.URL.Query()
	f := core.EventFilter{Type: q.Get("type"), App: q.Get("app"), Q: strings.TrimSpace(q.Get("q"))}
	if b := q.Get("before"); b != "" {
		if t, err := time.Parse(time.RFC3339Nano, b); err == nil {
			f.Before = &t
		}
	}
	evs, err := s.Svc.ListEvents(c.R.Context(), c.WS.ID, f)
	if err != nil {
		return err
	}
	return c.OK(evs)
}

func (s *Server) eventMeta(c *Ctx) error {
	m, err := s.Svc.EventTypes(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	out := map[string]any{"types": m["types"], "apps": m["apps"]}
	if s.Svc.Bus != nil {
		out["queue"] = s.Svc.Bus.Queue().Kind()
	}
	return c.OK(out)
}

func (s *Server) getEvent(c *Ctx) error {
	e, err := s.Svc.GetEvent(c.R.Context(), c.WS.ID, c.Param("id"))
	if err != nil {
		return err
	}
	return c.OK(e)
}

func (s *Server) listRuns(c *Ctx) error {
	rs, err := s.Svc.ListAutomationRuns(c.R.Context(), c.WS.ID, c.R.URL.Query().Get("status"))
	if err != nil {
		return err
	}
	return c.OK(rs)
}

func (s *Server) retryRun(c *Ctx) error {
	if err := s.Svc.RetryAutomationRun(c.R.Context(), c.WS.ID, c.Param("id")); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) listDeliveries(c *Ctx) error {
	ds, err := s.Svc.ListDeliveries(c.R.Context(), c.WS.ID, c.R.URL.Query().Get("status"))
	if err != nil {
		return err
	}
	return c.OK(ds)
}

func (s *Server) listSubscriptions(c *Ctx) error {
	subs, err := s.Svc.ListSubscriptions(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(subs)
}

func (s *Server) createSubscription(c *Ctx) error {
	var in struct {
		Name  string   `json:"name"`
		URL   string   `json:"url"`
		Types []string `json:"types"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	sub, secret, err := s.Svc.CreateSubscription(c.R.Context(), c.WS.ID, c.P.UserID, in.Name, in.URL, in.Types)
	if err != nil {
		return err
	}
	return c.JSON(201, map[string]any{"subscription": sub, "secret": secret})
}

func (s *Server) updateSubscription(c *Ctx) error {
	var in struct {
		Name    *string  `json:"name"`
		URL     *string  `json:"url"`
		Types   []string `json:"types"`
		Enabled *bool    `json:"enabled"`
		Rotate  bool     `json:"rotate_secret"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	secret, err := s.Svc.UpdateSubscription(c.R.Context(), c.WS.ID, c.Param("id"), in.Name, in.URL, in.Types, in.Enabled, in.Rotate)
	if err != nil {
		return err
	}
	out := map[string]any{"ok": true}
	if secret != "" {
		out["secret"] = secret
	}
	return c.OK(out)
}

func (s *Server) deleteSubscription(c *Ctx) error {
	if err := s.Svc.DeleteSubscription(c.R.Context(), c.WS.ID, c.Param("id")); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

// ---- instance settings ----

func (s *Server) getSetting(c *Ctx) error {
	v, err := s.Svc.GetSetting(c.R.Context(), c.Param("key"))
	if err != nil {
		return err
	}
	return c.OK(v)
}

func (s *Server) putSetting(c *Ctx) error {
	var in core.SettingInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	v, err := s.Svc.SaveSetting(c.R.Context(), c.Param("key"), in, c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(v)
}

func (s *Server) resetSetting(c *Ctx) error {
	v, err := s.Svc.ResetSetting(c.R.Context(), c.Param("key"), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(v)
}

func (s *Server) testSetting(c *Ctx) error {
	var in core.SettingInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	r, err := s.Svc.TestSetting(c.R.Context(), c.Param("key"), in)
	if err != nil {
		return err
	}
	return c.OK(r)
}
