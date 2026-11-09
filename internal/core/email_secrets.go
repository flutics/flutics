package core

import (
	"context"
	"strings"

	"github.com/meadow-platform/meadow/internal/email"
)

// resolveEmailSecrets replaces {{secret:name}} in the rendered subject and bodies
// with the app's declared secret. It runs at send time and **before** any
// branding is appended, so no secret is ever stored in meadow.email_outbox or
// the delivery log, and instance branding is added as literal text that can
// never be read as executable marker syntax. Only secrets declared in the app
// manifest are honoured; an undeclared or missing secret fails the delivery
// instead of sending placeholder text.
func (s *Service) resolveEmailSecrets(ctx context.Context, wsID, appSlug string, msg *email.Message) error {
	if !emailHasSecretMarker(msg) {
		return nil
	}
	var appID string
	err := s.DB.QueryRow(ctx, `select id from meadow.apps where workspace_id = $1 and slug = $2`, wsID, appSlug).Scan(&appID)
	if err != nil {
		return err
	}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return err
	}
	resolve := func(in string) (string, error) {
		var rerr error
		out := tmplRe.ReplaceAllStringFunc(in, func(m string) string {
			name, ok := strings.CutPrefix(tmplRe.FindStringSubmatch(m)[1], "secret:")
			if !ok {
				return m
			}
			v, err := s.resolveAppSecret(ctx, rt, name, "email")
			if err != nil {
				rerr = err
				return m
			}
			return v
		})
		return out, rerr
	}
	if msg.Subject, err = resolve(msg.Subject); err != nil {
		return err
	}
	if msg.Text, err = resolve(msg.Text); err != nil {
		return err
	}
	msg.HTML, err = resolve(msg.HTML)
	return err
}

func emailHasSecretMarker(msg *email.Message) bool {
	for _, s := range []string{msg.Subject, msg.Text, msg.HTML} {
		for _, loc := range tmplRe.FindAllStringSubmatchIndex(s, -1) {
			if strings.HasPrefix(s[loc[2]:loc[3]], "secret:") {
				return true
			}
		}
	}
	return false
}
