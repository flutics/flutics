package seed

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/meadow-platform/meadow/internal/roadmapseed"
)

func roadmapIssueStatus(s string) string {
	switch s {
	case "next":
		return "todo"
	case "review":
		return "in_review"
	default:
		return s
	}
}

func roadmapIssuePriority(p string) string {
	switch p {
	case "P0":
		return "urgent"
	case "P1":
		return "high"
	case "P2":
		return "medium"
	default:
		return "medium"
	}
}

func seedRoadmap(ctx context.Context, w *rowWriter, now time.Time) error {
	ids := w.ids
	rm := schemaOf(ctx, w.s, "roadmap")
	if err := w.as("admin"); err != nil {
		return err
	}
	var boardID string
	wf := `{"edges":{"backlog":["todo"],"todo":["backlog","in_progress"],"in_progress":["todo","in_review"],"in_review":["in_progress","done"],"done":["todo"]},"from_any":["canceled","duplicate"]}`
	cards := roadmapseed.Cards
	err := w.tx.QueryRow(w.ctx, `select id from `+rm+`.boards where key_prefix = 'MDW'`).Scan(&boardID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = w.tx.QueryRow(w.ctx, `insert into `+rm+`.boards(name, key_prefix, description, workflow, next_key, created_by) values ('Meadow','MDW','Meadow platform engineering',$1::json,$2,$3) returning id`,
			wf, len(cards)+1, ids["admin"]).Scan(&boardID)
	}
	if err != nil {
		return err
	}
	pos := map[string]float64{}
	for i, c := range cards {
		st := roadmapIssueStatus(c.Status)
		pos[st] += 1000
		var owner, code, est any
		if c.Owner == "-" {
			owner = ids[roadmapseed.OwnersByArea[c.Area]]
		} else if c.Owner != "" {
			owner = ids[c.Owner]
		}
		if c.Code != "" {
			code = c.Code
		}
		if c.Days > 0 {
			est = int(c.Days + 0.49)
		}
		keyNum := i + 1
		issueKey := fmt.Sprintf("MDW-%d", keyNum)
		ts := now.Add(-time.Duration(len(cards)-i) * time.Hour)
		if err := w.exec("admin", `insert into `+rm+`.issues(board_id, issue_key, key_num, code, title, description, status, position, priority, area, plan, plan_section, estimate, owner_id, created_by, created_at, updated_at)
			values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$16)`,
			boardID, issueKey, keyNum, code, c.Title, c.Desc, st, pos[st], roadmapIssuePriority(c.Prio), c.Area, c.Plan, c.Section, est, owner, ids["admin"], ts); err != nil {
			return err
		}
	}
	return nil
}
