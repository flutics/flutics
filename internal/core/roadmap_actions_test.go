package core

import (
	"os"
	"strings"
	"testing"
)

func TestRoadmapStartSprintAsMember(t *testing.T) {
	f := setup(t)
	eventsOutbox(f)
	slug := "rd-spr-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	if len(slug) > 40 {
		slug = slug[:40]
	}
	yaml, err := os.ReadFile("../../examples/roadmap/meadow.yaml")
	must(t, err)
	yaml = []byte(strings.Replace(string(yaml), "slug: roadmap", "slug: "+slug, 1))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 30/min", "rate_limit: 10000/min"))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 60/min", "rate_limit: 10000/min"))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 120/min", "rate_limit: 10000/min"))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 20/min", "rate_limit: 10000/min"))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 10/min", "rate_limit: 10000/min"))

	pr, err := f.publish(t, f.wsA, f.owner, string(yaml))
	must(t, err)
	app := pr.App.ID
	admins, err := f.s.CreateGroup(ctx, f.wsA.ID, "platform-admins", "", "local", nil)
	must(t, err)
	must(t, f.s.SetGroupMembers(ctx, f.wsA.ID, admins.ID, []string{f.owner.ID}))
	admin := f.ident(t, f.owner, f.wsA)
	alice := f.ident(t, f.alice, f.wsA)

	br, err := f.s.RunAction(ctx, app, "create_board", map[string]any{
		"name": "Test", "key_prefix": "TST",
	}, admin, nil)
	must(t, err)
	boardID := br.Rows[0]["id"].(string)

	sp, err := f.s.RunAction(ctx, app, "create_sprint", map[string]any{
		"board_id": boardID, "name": "Sprint A", "capacity": 40,
	}, admin, nil)
	must(t, err)
	sprintID := sp.Rows[0]["id"].(string)

	_, err = f.s.RunAction(ctx, app, "start_sprint", map[string]any{
		"board_id": boardID, "sprint_id": sprintID,
	}, alice, nil)
	must(t, err)

	active, err := f.s.RunQuery(ctx, app, "active_sprint", map[string]any{"board_id": boardID}, alice)
	must(t, err)
	if len(active.Rows) == 0 || active.Rows[0]["id"] != sprintID {
		t.Fatalf("active sprint: %+v", active.Rows)
	}
}

func TestRoadmapIssueFieldHistory(t *testing.T) {
	f := setup(t)
	eventsOutbox(f)
	slug := "rd-hist-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	if len(slug) > 40 {
		slug = slug[:40]
	}
	yaml, err := os.ReadFile("../../examples/roadmap/meadow.yaml")
	must(t, err)
	yaml = []byte(strings.Replace(string(yaml), "slug: roadmap", "slug: "+slug, 1))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 30/min", "rate_limit: 10000/min"))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 60/min", "rate_limit: 10000/min"))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 120/min", "rate_limit: 10000/min"))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 20/min", "rate_limit: 10000/min"))
	yaml = []byte(strings.ReplaceAll(string(yaml), "rate_limit: 10/min", "rate_limit: 10000/min"))
	pr, err := f.publish(t, f.wsA, f.owner, string(yaml))
	must(t, err)
	app := pr.App.ID
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from meadow.apps where id = $1`, app).Scan(&schema))
	var trg int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from pg_trigger t
		join pg_class c on c.oid = t.tgrelid join pg_namespace n on n.oid = c.relnamespace
		where n.nspname = $1 and c.relname = 'issues' and t.tgname = 'trg_issue_field_activity' and not t.tgisinternal`, schema).Scan(&trg))
	var fn int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from pg_proc p
		join pg_namespace n on n.oid = p.pronamespace
		where n.nspname = $1 and p.proname = 'log_issue_field_changes'`, schema).Scan(&fn))
	if trg != 1 || fn != 1 {
		t.Fatalf("issue audit hook not installed on %s (trigger=%d function=%d)", schema, trg, fn)
	}
	admins, err := f.s.CreateGroup(ctx, f.wsA.ID, "platform-admins", "", "local", nil)
	must(t, err)
	must(t, f.s.SetGroupMembers(ctx, f.wsA.ID, admins.ID, []string{f.owner.ID}))
	admin := f.ident(t, f.owner, f.wsA)
	br, err := f.s.RunAction(ctx, app, "create_board", map[string]any{"name": "B", "key_prefix": "HST"}, admin, nil)
	must(t, err)
	boardID := br.Rows[0]["id"].(string)
	_, err = f.s.RunAction(ctx, app, "create_issue", map[string]any{
		"board_id": boardID, "title": "Before", "area": "product", "status": "backlog", "position": 1000,
	}, admin, nil)
	must(t, err)
	list, err := f.s.RunQuery(ctx, app, "list_issues", map[string]any{"board_id": boardID}, admin)
	must(t, err)
	if len(list.Rows) == 0 {
		t.Fatal("no issues")
	}
	issueID := list.Rows[0]["id"].(string)
	_, err = f.s.RunAction(ctx, app, "update_issue", map[string]any{"id": issueID, "title": "After"}, admin, nil)
	must(t, err)
	list2, err := f.s.RunQuery(ctx, app, "list_issues", map[string]any{"board_id": boardID, "search": "After"}, admin)
	must(t, err)
	if list2.Rows[0]["title"] != "After" {
		t.Fatalf("title not updated: %+v", list2.Rows[0])
	}
	act, err := f.s.RunQuery(ctx, app, "issue_activity", map[string]any{"issue_id": issueID}, admin)
	must(t, err)
	var found bool
	for _, row := range act.Rows {
		if row["kind"] == "field_change" && row["field_name"] == "title" && row["old_value"] == "Before" && row["new_value"] == "After" {
			found = true
		}
	}
	if !found {
		t.Fatalf("field history: %+v", act.Rows)
	}
}
