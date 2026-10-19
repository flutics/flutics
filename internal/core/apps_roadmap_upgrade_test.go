package core

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/roadmapseed"
)

func TestPublishRoadmapV110ToV221RealPostgres(t *testing.T) {
	f := setup(t)
	slug := "roadmap-upg-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	if len(slug) > 40 {
		slug = slug[:40]
	}

	admins, err := f.s.CreateGroup(ctx, f.wsA.ID, "platform-admins", "", "local", nil)
	must(t, err)
	must(t, f.s.SetGroupMembers(ctx, f.wsA.ID, admins.ID, []string{f.owner.ID}))

	v110, err := os.ReadFile("../manifest/testdata/roadmap-v1.1.0.yaml")
	must(t, err)
	v110Str := strings.Replace(string(v110), "slug: roadmap", "slug: "+slug, 1)
	v110Str = strings.ReplaceAll(v110Str, "rate_limit: 30/min", "rate_limit: 10000/min")
	v110Str = strings.ReplaceAll(v110Str, "rate_limit: 60/min", "rate_limit: 10000/min")
	v110Str = strings.ReplaceAll(v110Str, "rate_limit: 120/min", "rate_limit: 10000/min")
	v110Str = strings.ReplaceAll(v110Str, "rate_limit: 20/min", "rate_limit: 10000/min")
	v110Str = strings.ReplaceAll(v110Str, "rate_limit: 10/min", "rate_limit: 10000/min")
	v110 = []byte(v110Str)
	pr, err := f.publish(t, f.wsA, f.owner, string(v110))
	must(t, err)

	id := f.ident(t, f.owner, f.wsA)
	cards := roadmapseed.V110Cards()
	if len(cards) != 71 {
		t.Fatalf("expected 71 v1.1 cards, got %d", len(cards))
	}
	cardIDs := make([]string, 0, 71)
	pos := map[string]float64{}
	for _, c := range cards {
		pos[c.Status] += 1000
		args := map[string]any{
			"title": c.Title, "area": c.Area, "status": c.Status, "position": pos[c.Status],
			"priority": c.Prio, "plan": c.Plan, "plan_section": c.Section,
		}
		if c.Code != "" {
			args["code"] = c.Code
		}
		if c.Desc != "" {
			args["description"] = c.Desc
		}
		if c.Days > 0 {
			args["estimate_days"] = c.Days
		}
		res, err := f.s.RunAction(ctx, pr.App.ID, "create_card", args, id, nil)
		must(t, err)
		cid, _ := res.Rows[0]["id"].(string)
		if cid == "" {
			t.Fatalf("create_card missing id: %+v", res.Rows[0])
		}
		cardIDs = append(cardIDs, cid)
	}

	// 14 activity rows (status moves), same shape as a v1.1.0 backup.
	moves := [][2]string{
		{"backlog", "next"}, {"next", "in_progress"}, {"in_progress", "review"}, {"review", "done"},
		{"done", "next"}, {"next", "backlog"}, {"backlog", "next"}, {"next", "in_progress"},
		{"in_progress", "next"}, {"next", "review"}, {"review", "in_progress"}, {"in_progress", "done"},
		{"done", "backlog"}, {"backlog", "in_progress"},
	}
	for i, mv := range moves {
		_, err := f.s.RunAction(ctx, pr.App.ID, "log_move", map[string]any{
			"card_id": cardIDs[i%len(cardIDs)], "from_status": mv[0], "to_status": mv[1],
		}, id, nil)
		must(t, err)
	}

	_, err = f.s.RunAction(ctx, pr.App.ID, "set_setting", map[string]any{
		"name": "default_plan", "value": "roadmap",
	}, id, nil)
	must(t, err)

	roadmapYAML, err := os.ReadFile("../../examples/roadmap/meadow.yaml")
	must(t, err)
	roadmapYAML = []byte(strings.Replace(string(roadmapYAML), "slug: roadmap", "slug: "+slug, 1))
	v221 := []byte(strings.Replace(string(roadmapYAML), "version: 2.2.2", "version: 2.2.1", 1))
	_, err = f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: v221, Bundle: []byte("export default function App(){return null}"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test", Force: true,
	})
	must(t, err)

	dry, err := f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: roadmapYAML, Bundle: []byte("export default function App(){return null}"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test", DryRun: true,
	})
	must(t, err)
	for _, s := range dry.Plan.Steps {
		if s.Op == "create_table" || s.Op == "rename_table" {
			t.Fatalf("2.2.2 republish plan must not create or rename tables, got %s %s", s.Op, s.Target)
		}
	}
	_, err = f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: roadmapYAML, Bundle: []byte("export default function App(){return null}"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test",
	})
	must(t, err)

	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from meadow.apps where id = $1`, pr.App.ID).Scan(&schema))
	S := quoteSchema(schema)

	var issueCount int
	must(t, f.s.DB.QueryRow(ctx, fmt.Sprintf(`select count(*) from %s.issues`, S)).Scan(&issueCount))
	if issueCount != 71 {
		t.Fatalf("expected 71 issues, got %d", issueCount)
	}

	rows, err := f.s.DB.Query(ctx, fmt.Sprintf(`select issue_key, status, priority, estimate from %s.issues order by key_num`, S))
	must(t, err)
	defer rows.Close()
	validSt := map[string]bool{"backlog": true, "todo": true, "in_progress": true, "in_review": true, "done": true, "canceled": true, "duplicate": true}
	validPr := map[string]bool{"urgent": true, "high": true, "medium": true, "low": true, "none": true}
	n := 0
	for rows.Next() {
		n++
		var key, st, pr string
		var est *int
		must(t, rows.Scan(&key, &st, &pr, &est))
		if key != fmt.Sprintf("MDW-%d", n) {
			t.Fatalf("issue_key %q at position %d, want MDW-%d", key, n, n)
		}
		if !validSt[st] {
			t.Fatalf("invalid status %q on %s", st, key)
		}
		if !validPr[pr] {
			t.Fatalf("invalid priority %q on %s", pr, key)
		}
	}
	// Spot-check estimates migrated from estimate_days (column is dropped after upgrade).
	var estCount int
	must(t, f.s.DB.QueryRow(ctx, fmt.Sprintf(`select count(*) from %s.issues where estimate is not null`, S)).Scan(&estCount))
	if estCount < 30 {
		t.Fatalf("expected many migrated estimates, got %d rows with estimate", estCount)
	}
	if n != 71 {
		t.Fatalf("scanned %d issues", n)
	}

	var actCount int
	must(t, f.s.DB.QueryRow(ctx, fmt.Sprintf(`select count(*) from %s.issue_activity ia where exists (select 1 from %s.issues i where i.id = ia.issue_id)`, S, S)).Scan(&actCount))
	if actCount != 14 {
		t.Fatalf("expected 14 linked activity rows, got %d", actCount)
	}

	var nextKey int
	must(t, f.s.DB.QueryRow(ctx, fmt.Sprintf(`select next_key from %s.boards where key_prefix = 'MDW'`, S)).Scan(&nextKey))
	if nextKey != 72 {
		t.Fatalf("boards.next_key want 72, got %d", nextKey)
	}

	var settingCount int
	must(t, f.s.DB.QueryRow(ctx, fmt.Sprintf(`select count(*) from %s.settings where name = 'default_plan'`, S)).Scan(&settingCount))
	if settingCount != 1 {
		t.Fatalf("expected settings row, got %d", settingCount)
	}
}

func quoteSchema(schema string) string {
	return `"` + strings.ReplaceAll(schema, `"`, `""`) + `"`
}
