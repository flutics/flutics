package server

import "net/http"

// Record comments are called from the app iframe (app token); the notifications
// inbox belongs to the signed-in user and is read by the shell.

func (s *Server) listComments(c *Ctx) error {
	a, err := s.appCaller(c)
	if err != nil {
		return err
	}
	out, err := s.Svc.ListComments(c.R.Context(), a.ID, c.P.UserID, c.Param("table"), c.Param("id"))
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"comments": out})
}

func (s *Server) addComment(c *Ctx) error {
	a, err := s.appCaller(c)
	if err != nil {
		return err
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	out, err := s.Svc.AddComment(c.R.Context(), a.ID, c.P.UserID, c.Param("table"), c.Param("id"), in.Body)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, out)
}

func (s *Server) listNotifications(c *Ctx) error {
	out, unread, err := s.Svc.ListNotifications(c.R.Context(), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"notifications": out, "unread": unread})
}

// markNotificationsRead marks the listed ids read; an empty list marks all.
func (s *Server) markNotificationsRead(c *Ctx) error {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.MarkNotificationsRead(c.R.Context(), c.P.UserID, in.IDs); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}
