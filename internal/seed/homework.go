package seed

import (
	"context"
	"encoding/hex"
	"time"

	"github.com/flutics/meadow/internal/auth"
	"github.com/flutics/meadow/internal/core"
)

// homeworkDemoToken is the student link seeded for local dev (path segment under /p/.../homework/t/).
const homeworkDemoToken = "demo-seed-student-link-token-0001"

// SeedHomeworkDemo creates one assignment with a student link for the public homework app.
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
	due := time.Now().Add(7 * 24 * time.Hour)
	var asgID string
	err = s.DB.QueryRow(ctx, `insert into `+schema+`.assignments(title, instructions_md, teacher_name, due_at)
		values ('Photosynthesis check-in', 'Answer in your own words.', 'Ms. Rivera', $1) returning id`, due).Scan(&asgID)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into `+schema+`.questions(assignment_id, position, kind, prompt_md, text_mode)
		values ($1, 0, 'text', 'What do plants need for photosynthesis?', 'short'),
		       ($1, 1, 'audio', 'In one sentence, explain why leaves are green.', 'short')`, asgID)
	if err != nil {
		return err
	}
	hash := hex.EncodeToString(auth.HashToken(homeworkDemoToken))
	_, err = s.DB.Exec(ctx, `insert into `+schema+`.student_links(assignment_id, student_name, token_hash, expires_at)
		values ($1, 'Student A', $2, $3)`, asgID, hash, due)
	return err
}
