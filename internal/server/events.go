package server

import (
	"fmt"
	"strings"
	"time"

	"github.com/meadow-platform/meadow/internal/core"
)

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

func (s *Server) redriveOutbox(c *Ctx) error {
	seq, err := parseSeq(c.Param("seq"))
	if err != nil {
		return &core.Error{Status: 400, Msg: "invalid outbox seq"}
	}
	if err := s.Svc.RedriveOutbox(c.R.Context(), c.WS.ID, seq); err != nil {
		return err
	}
	return c.OK(map[string]string{"status": "queued"})
}

func parseSeq(s string) (int64, error) {
	var n int64
	_, err := fmt.Sscanf(s, "%d", &n)
	return n, err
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
	if c.Param("key") == core.SettingEmail {
		if e := emailTestFailure(r); e != nil {
			return e
		}
	}
	return c.OK(r)
}
