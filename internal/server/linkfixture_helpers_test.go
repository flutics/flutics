package server

import (
	"context"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

const (
	linkfixturePublisherSlug = "linkfixture-publisher"
	linkfixtureSlug          = "linkfixture"
	linkFixtureToken         = "demo-capability-link-token-00000001"
)

func publishLinkFixtures(t *testing.T, e *env) {
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsA.ID)
	for _, slug := range []string{linkfixturePublisherSlug, linkfixtureSlug} {
		yaml, err := os.ReadFile("testdata/" + slug + "/flutics.yaml")
		must(t, err)
		_, err = e.svc.Publish(ctx, core.PublishInput{
			WorkspaceID: e.wsA.ID, ManifestYAML: yaml, Bundle: []byte("export default function App(){return null}"),
			ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test", AllowRawSQL: true,
		})
		must(t, err)
	}
	hw, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), linkfixtureSlug)
	detail, err := e.svc.GetApp(ctx, core.WorkspaceID(e.wsA.ID), core.AppSlug(hw.Slug))
	must(t, err)
	_, err = e.svc.SetAppAudience(ctx, e.wsA.ID, hw.ID, e.users["admin"].ID, detail.Manifest, core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: true,
	})
	must(t, err)
	must(t, seedLinkFixtureDemo(ctx, e.svc, e.wsA.ID, e.users["admin"].ID))
}

func seedLinkFixtureDemo(ctx context.Context, s *core.Service, wsID, adminID string) error {
	teacher, err := s.FindAppInWorkspace(ctx, core.WorkspaceID(wsID), linkfixturePublisherSlug)
	if err != nil {
		return nil
	}
	hw, err := s.FindAppInWorkspace(ctx, core.WorkspaceID(wsID), linkfixtureSlug)
	if err != nil {
		return nil
	}
	detail, err := s.GetApp(ctx, core.WorkspaceID(wsID), core.AppSlug(hw.Slug))
	if err != nil || detail.Manifest == nil {
		return err
	}
	var schema string
	if err := s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, teacher.ID).Scan(&schema); err != nil {
		return err
	}
	var exists bool
	if err := s.DB.QueryRow(ctx, `select exists(select 1 from `+schema+`.assignments where title = 'Photosynthesis check-in')`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	var classID string
	if err := s.DB.QueryRow(ctx, `insert into `+schema+`.classes(name, owner_id) values ('Biology 101', $1) returning id`, adminID).Scan(&classID); err != nil {
		return err
	}
	var studentAID string
	if err := s.DB.QueryRow(ctx, `insert into `+schema+`.students(class_id, name) values ($1, 'Student A') returning id`, classID).Scan(&studentAID); err != nil {
		return err
	}
	due := time.Now().Add(7 * 24 * time.Hour)
	var asgID string
	if err := s.DB.QueryRow(ctx, `insert into `+schema+`.assignments(class_id, title, instructions_md, due_at, status, owner_id)
		values ($1, 'Photosynthesis check-in', 'Answer in your own words.', $2, 'published', $3) returning id`, classID, due, adminID).Scan(&asgID); err != nil {
		return err
	}
	if _, err := s.DB.Exec(ctx, `insert into `+schema+`.questions(assignment_id, position, kind, prompt_md, required, points)
		values ($1, 0, 'text', 'What do plants need for photosynthesis?', true, 5),
		       ($1, 1, 'audio', 'In one sentence, explain why leaves are green.', true, 5)`, asgID); err != nil {
		return err
	}
	hash := hex.EncodeToString(auth.HashToken(linkFixtureToken))
	_, err = s.DB.Exec(ctx, `insert into `+schema+`.student_links(assignment_id, student_id, token_hash)
		values ($1, $2, $3)`, asgID, studentAID, hash)
	return err
}

func linkFixtureRT(t *testing.T, e *env, token string) (*client, string) {
	hw, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), linkfixtureSlug)
	tok, _, err := auth.NewKeyRing(e.svc.Cfg.Secret, "").SignAppTokenWithLinkEpoch("", hw.ID, e.wsA.ID, token, e.svc.SharesEpoch(ctx, e.wsA.ID))
	must(t, err)
	c := e.anon()
	c.bearer = tok
	return c, hw.ID
}
