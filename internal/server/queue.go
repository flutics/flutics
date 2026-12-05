package server

import (
	"encoding/json"
	"io"

	"github.com/flutics/flutics/internal/core"
)

// queueSend stores a queued action; it runs later as the caller.
func (s *Server) queueSend(c *Ctx) error {
	a, err := s.appCaller(c)
	if err != nil {
		return err
	}
	var b struct {
		Args      map[string]any `json:"args"`
		DedupeKey string         `json:"dedupe_key"`
	}
	// Room for the 16 KiB of arguments the core allows, however they are spaced.
	dec := json.NewDecoder(io.LimitReader(c.R.Body, 64<<10))
	dec.UseNumber() // large integers are stored as sent
	if err := dec.Decode(&b); err != nil {
		return &core.Error{Status: 400, Msg: "invalid JSON body"}
	}
	if err := s.Svc.Enqueue(c.R.Context(), a.ID, c.Param("action"), b.Args, c.P.UserID, b.DedupeKey); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}
