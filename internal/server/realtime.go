package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/core"
)

// realtimeWriteTimeout drops a client that stops reading. A variable for tests.
var realtimeWriteTimeout = 10 * time.Second

// realtimeStream answers with server-sent events: a gap per subscription that
// may have missed messages, then ready, then messages and heartbeats. It ends no
// later than the app token, or when the server shuts down; the client reconnects
// with a new token and its cursors.
func (s *Server) realtimeStream(c *Ctx) error {
	a, err := s.appCaller(c)
	if err != nil {
		return err
	}
	var b struct {
		Subscribe []core.RealtimeSubscription `json:"subscribe"`
	}
	if err := json.NewDecoder(io.LimitReader(c.R.Body, 16<<10)).Decode(&b); err != nil {
		return &core.Error{Status: 400, Msg: "invalid JSON body"}
	}
	if s.streams.Err() != nil {
		return &core.Error{Status: 503, Msg: "server is shutting down", RetryAfter: 1}
	}
	ctx, cancel := context.WithDeadline(c.R.Context(), c.P.AppExpiry)
	defer cancel()
	defer context.AfterFunc(s.streams, cancel)()
	st, err := s.Svc.OpenRealtime(ctx, a.ID, c.P.UserID, b.Subscribe)
	if err != nil {
		return err
	}
	defer st.Close()
	if sw, ok := c.W.(*statusWriter); ok {
		sw.stream = true
	}

	rc := http.NewResponseController(c.W)
	// The deadline covers one write only: a quiet stream has none pending.
	write := func(events string) error {
		if err := rc.SetWriteDeadline(time.Now().Add(realtimeWriteTimeout)); err != nil {
			return err
		}
		if _, err := io.WriteString(c.W, events); err != nil {
			return err
		}
		if err := rc.Flush(); err != nil {
			return err
		}
		return rc.SetWriteDeadline(time.Time{})
	}
	c.W.Header().Set("Content-Type", "text/event-stream")
	c.W.Header().Set("Cache-Control", "no-store")
	c.W.Header().Set("X-Accel-Buffering", "no") // nginx would hold events back
	var open strings.Builder
	for _, g := range st.Gaps {
		sseEvent(&open, "gap", g)
	}
	sseEvent(&open, "ready", map[string]any{"subscriptions": st.Accepted})
	// The status is sent, so a failure from here on only ends the stream.
	if err := write(open.String()); err != nil {
		return nil
	}
	err = st.Run(ctx, func(msgs []core.RealtimeMessage) error {
		if len(msgs) == 0 {
			return write(": heartbeat\n\n")
		}
		var out strings.Builder
		for _, m := range msgs {
			sseEvent(&out, "message", m)
		}
		return write(out.String())
	})
	if err != nil {
		s.log.InfoContext(c.R.Context(), "realtime stream ended", "app", a.ID, "err", err)
	}
	return nil
}

// sseEvent appends one event. JSON has no raw newlines, so data is one line.
func sseEvent(w io.Writer, name string, data any) {
	j, err := json.Marshal(data)
	if err != nil {
		return // strings, numbers and JSON read from Postgres always marshal
	}
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, j)
}
