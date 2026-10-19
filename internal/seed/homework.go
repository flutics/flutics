package seed

import (
	"context"
	"encoding/hex"
	"time"

	"github.com/meadow-platform/meadow/internal/auth"
	"github.com/meadow-platform/meadow/internal/core"
)

// HomeworkDemoToken is the raw student link token (path segment under /p/.../homework/t/).
const HomeworkDemoToken = "demo-seed-student-link-token-0001"

// SeedHomeworkDemo creates class, students, published assignment, and link for the public homework app.
func SeedHomeworkDemo(ctx context.Context, s *core.Service, salesID, adminID string) error {
	teacher, err := s.FindApp(ctx, "homework-teacher")
	if err != nil {
		return nil
	}
	hw, err := s.FindApp(ctx, "homework")
	if err != nil {
		return nil
	}
	detail, err := s.GetApp(ctx, salesID, hw.Slug)
	if err != nil || detail.Manifest == nil {
		return err
	}
	aud, _ := s.GetAppAudience(ctx, hw.ID)
	if aud == nil || aud.Mode != core.AudiencePublic || !aud.PublicEnabled {
		_, err = s.SetAppAudience(ctx, salesID, hw.ID, adminID, detail.Manifest, core.SetAppAudienceInput{
			Mode: core.AudiencePublic, PublicEnabled: true,
		})
		if err != nil {
			return err
		}
	}
	var schema string
	if err := s.DB.QueryRow(ctx, `select schema_name from meadow.apps where id = $1`, teacher.ID).Scan(&schema); err != nil {
		return err
	}
	var exists bool
	if err := s.DB.QueryRow(ctx, `select exists(select 1 from `+schema+`.assignments where title = 'Photosynthesis check-in')`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	_, _ = s.DB.Exec(ctx, `update meadow.users set name = 'Ms. Rivera' where id = $1`, adminID)

	var classID string
	err = s.DB.QueryRow(ctx, `insert into `+schema+`.classes(name, owner_id) values ('Biology 101', $1) returning id`, adminID).Scan(&classID)
	if err != nil {
		return err
	}
	var studentAID string
	err = s.DB.QueryRow(ctx, `insert into `+schema+`.students(class_id, name) values ($1, 'Student A') returning id`, classID).Scan(&studentAID)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into `+schema+`.students(class_id, name) values ($1, 'Student B'), ($1, 'Student C')`, classID)
	if err != nil {
		return err
	}
	due := time.Now().Add(7 * 24 * time.Hour)
	var asgID string
	err = s.DB.QueryRow(ctx, `insert into `+schema+`.assignments(class_id, title, instructions_md, due_at, status, owner_id)
		values ($1, 'Photosynthesis check-in', 'Answer in your own words.', $2, 'published', $3) returning id`, classID, due, adminID).Scan(&asgID)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into `+schema+`.questions(assignment_id, position, kind, prompt_md, required, points)
		values ($1, 0, 'text', 'What do plants need for photosynthesis?', true, 5),
		       ($1, 1, 'audio', 'In one sentence, explain why leaves are green.', true, 5)`, asgID)
	if err != nil {
		return err
	}
	hash := hex.EncodeToString(auth.HashToken(HomeworkDemoToken))
	_, err = s.DB.Exec(ctx, `insert into `+schema+`.student_links(assignment_id, student_id, token_hash)
		values ($1, $2, $3)`, asgID, studentAID, hash)
	return err
}
