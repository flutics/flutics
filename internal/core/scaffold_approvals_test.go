package core

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/scaffold"
)

func publishScaffold(t *testing.T, f *fixture, slug, template string, yamlExtra string) string {
	t.Helper()
	files, err := scaffold.Files(slug, "Scaffold "+template, template)
	must(t, err)
	yaml := files["flutics.yaml"]
	if yamlExtra != "" {
		yaml = strings.Replace(yaml, "  - id: create_request", yamlExtra+"  - id: create_request", 1)
	}
	pr, err := f.publish(t, f.wsA, f.builder, yaml)
	must(t, err)
	return pr.App.ID
}

func TestScaffoldApprovalsDecideRules(t *testing.T) {
	f := setup(t)
	app := publishScaffold(t, f, "approval-demo", "approvals", "")

	alice := f.ident(t, f.alice, f.wsA)
	carol := f.ident(t, f.carol, f.wsA)
	bob := f.ident(t, f.bob, f.wsA)

	req := map[string]any{
		"title": "Travel budget", "details": "Team offsite transport",
		"amount": 1200, "currency": "USD", "category": "travel",
		"cost_center": "OPS-100", "needed_by": "2030-06-01",
	}
	create, err := f.s.RunAction(ctx, app, "create_request", req, alice, nil)
	must(t, err)
	if create.RowCount != 2 {
		t.Fatalf("create rows: %d", create.RowCount)
	}

	_, err = f.s.RunAction(ctx, app, "create_request", map[string]any{
		"title": "Desk upgrade", "amount": 450, "category": "equipment",
		"cost_center": "FAC-01", "needed_by": "2030-07-01",
	}, carol, nil)
	must(t, err)
	all, err := f.s.RunQuery(ctx, app, "list_requests", nil, carol)
	must(t, err)
	ids := map[string]string{}
	for _, row := range all.Rows {
		ids[row["title"].(string)] = row["id"].(string)
	}
	reqID, ownID := ids["Travel budget"], ids["Desk upgrade"]

	for _, who := range []struct {
		id   *Identity
		want int
	}{{alice, 1}, {bob, 0}, {carol, 2}} {
		list, err := f.s.RunQuery(ctx, app, "list_requests", nil, who.id)
		must(t, err)
		if len(list.Rows) != who.want {
			t.Fatalf("sees %d requests, want %d", len(list.Rows), who.want)
		}
	}

	if _, err := f.s.RunAction(ctx, app, "decide_request", map[string]any{
		"request_id": ownID,
		"decision":   "approved",
	}, carol, nil); status(err) != 422 || !strings.Contains(err.Error(), "own request") {
		t.Fatalf("self-approval want 422, got %v", err)
	}

	if _, err := f.s.RunAction(ctx, app, "decide_request", map[string]any{
		"request_id": reqID,
		"decision":   "approved",
		"reason":     "Within policy",
	}, bob, nil); status(err) != 403 {
		t.Fatalf("non-approver want 403, got %v", err)
	}

	if _, err := f.s.RunAction(ctx, app, "decide_request", map[string]any{
		"request_id": reqID,
		"decision":   "rejected",
	}, carol, nil); status(err) != 422 || !strings.Contains(err.Error(), "reason") {
		t.Fatalf("reject without reason want 422, got %v", err)
	}

	if _, err := f.s.RunAction(ctx, app, "decide_request", map[string]any{
		"request_id": reqID,
		"decision":   "approved",
		"reason":     "Within policy",
	}, carol, nil); err != nil {
		t.Fatalf("approver decide: %v", err)
	}

	if _, err := f.s.RunAction(ctx, app, "decide_request", map[string]any{
		"request_id": reqID,
		"decision":   "rejected",
	}, carol, nil); status(err) != 422 || !strings.Contains(err.Error(), "already decided") {
		t.Fatalf("second decision want 422, got %v", err)
	}
}

func TestScaffoldApprovalsSampleGuards(t *testing.T) {
	f := setup(t)
	extra := `  - id: insert_request_raw
    kind: insert_data
    table: requests
    args:
      title: {}
      amount: { type: number }
      category: { type: enum, ref: requests.category }
      cost_center: {}
      needed_by: { type: date }
      submitted_at: { type: timestamp }
      sample: { type: boolean, optional: true }
      requester_name: { type: text, optional: true }
`
	app := publishScaffold(t, f, "approval-sample", "approvals", extra)
	carol := f.ident(t, f.carol, f.wsA)
	bob := f.ident(t, f.bob, f.wsA)
	alice := f.ident(t, f.alice, f.wsA)

	if _, err := f.s.RunAction(ctx, app, "create_request", map[string]any{
		"title": "X", "amount": 10, "category": "other", "cost_center": "A", "needed_by": "2030-01-01",
		"requester_name": "Fake",
	}, alice, nil); err == nil {
		t.Fatal("create must not accept requester_name")
	}
	if _, err := f.s.RunAction(ctx, app, "insert_request_raw", map[string]any{
		"title": "S", "amount": 1, "category": "other", "cost_center": "A", "needed_by": "2030-01-01",
		"submitted_at": "2030-01-01T00:00:00Z", "sample": true,
	}, alice, nil); status(err) != 403 {
		t.Fatalf("requester insert sample want 403 from RLS, got %v", err)
	}
	if _, err := f.s.RunAction(ctx, app, "add_sample_request", map[string]any{
		"title": "Demo row", "amount": 50, "category": "other", "cost_center": "DEMO", "needed_by": "2030-02-01",
		"submitted_at": "2030-01-01T10:00:00Z", "requester_name": "Sample User",
	}, bob, nil); status(err) != 403 {
		t.Fatalf("non-approver add sample want 403, got %v", err)
	}
	if _, err := f.s.RunAction(ctx, app, "add_sample_request", map[string]any{
		"title": "Demo row", "amount": 50, "category": "other", "cost_center": "DEMO", "needed_by": "2030-02-01",
		"submitted_at": "2030-01-01T10:00:00Z", "requester_name": "Sample User",
	}, carol, nil); err != nil {
		t.Fatalf("approver add sample: %v", err)
	}
	list, err := f.s.RunQuery(ctx, app, "list_requests", map[string]any{"status": "pending"}, carol)
	must(t, err)
	var sampleID string
	for _, row := range list.Rows {
		if row["sample"] == true && row["requester_id"] == nil {
			sampleID = row["id"].(string)
		}
		if rid, _ := row["requester_id"].(string); rid == f.carol.ID {
			t.Fatal("sample row must not be self-approvable")
		}
	}
	if sampleID == "" {
		t.Fatal("missing sample row")
	}
	if _, err := f.s.RunAction(ctx, app, "decide_request", map[string]any{
		"request_id": sampleID, "decision": "approved",
	}, bob, nil); status(err) != 403 {
		t.Fatalf("non-approver decide sample want 403, got %v", err)
	}
}

func TestScaffoldApprovalsInsertApprovedDenied(t *testing.T) {
	f := setup(t)
	extra := `  - id: insert_request_raw
    kind: insert_data
    table: requests
    args:
      title: {}
      amount: { type: number }
      category: { type: enum, ref: requests.category }
      cost_center: {}
      needed_by: { type: date }
      status: { type: enum, ref: requests.status, optional: true }
`
	app := publishScaffold(t, f, "approval-insert", "approvals", extra)
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunAction(ctx, app, "insert_request_raw", map[string]any{
		"title": "Pre-approved", "amount": 10, "category": "other",
		"cost_center": "A", "needed_by": "2030-01-01", "status": "approved",
	}, alice, nil); status(err) != 403 {
		t.Fatalf("insert approved want 403 from RLS, got %v", err)
	}
}

func TestScaffoldInboxAccess(t *testing.T) {
	f := setup(t)
	app := publishScaffold(t, f, "inbox-demo", "inbox", "")
	alice := f.ident(t, f.alice, f.wsA)
	bob := f.ident(t, f.bob, f.wsA)
	carol := f.ident(t, f.carol, f.wsA)

	if _, err := f.s.RunAction(ctx, app, "open_thread", map[string]any{
		"subject": "VPN",
		"body":    "Cannot connect",
	}, alice, nil); err != nil {
		t.Fatal(err)
	}
	listAlice, err := f.s.RunQuery(ctx, app, "list_threads", nil, alice)
	must(t, err)
	if len(listAlice.Rows) != 1 {
		t.Fatalf("alice threads: %d", len(listAlice.Rows))
	}
	threadID := listAlice.Rows[0]["id"].(string)

	if _, err := f.s.RunQuery(ctx, app, "list_threads", nil, bob); err != nil {
		t.Fatalf("bob list: %v", err)
	}
	listBob, _ := f.s.RunQuery(ctx, app, "list_threads", nil, bob)
	if len(listBob.Rows) != 0 {
		t.Fatalf("bob should see no threads, got %d", len(listBob.Rows))
	}

	if _, err := f.s.RunQuery(ctx, app, "thread_messages", map[string]any{"thread_id": threadID}, bob); err != nil {
		t.Fatalf("bob messages query: %v", err)
	}
	msgsBob, _ := f.s.RunQuery(ctx, app, "thread_messages", map[string]any{"thread_id": threadID}, bob)
	if len(msgsBob.Rows) != 0 {
		t.Fatal("bob should see no messages")
	}

	if _, err := f.s.RunAction(ctx, app, "reply", map[string]any{
		"thread_id": threadID,
		"body":      "Same here",
	}, bob, nil); status(err) != 403 && status(err) != 404 && status(err) != 422 {
		t.Fatalf("bob reply want forbidden/not found, got %v", err)
	}

	if _, err := f.s.RunAction(ctx, app, "update_thread", map[string]any{
		"id": threadID, "status": "closed",
	}, alice, nil); status(err) != 403 {
		t.Fatalf("requester status change want 403, got %v", err)
	}

	if _, err := f.s.RunAction(ctx, app, "update_thread", map[string]any{
		"id": threadID, "status": "pending",
	}, carol, nil); err != nil {
		t.Fatalf("ops status change: %v", err)
	}
	if _, err := f.s.RunAction(ctx, app, "reply", map[string]any{"thread_id": threadID, "body": "Any news?"}, alice, nil); err != nil {
		t.Fatalf("requester reply: %v", err)
	}
	// The requester's own reply is the customer's side, and makes the thread unread for the team.
	msgs, err := f.s.RunQuery(ctx, app, "thread_messages", map[string]any{"thread_id": threadID}, carol)
	must(t, err)
	if last := msgs.Rows[len(msgs.Rows)-1]; last["body"] != "Any news?" || last["from_customer"] != true {
		t.Fatalf("requester reply: %v", last)
	}
	inbox := func() map[string]any {
		t.Helper()
		list, err := f.s.RunQuery(ctx, app, "list_threads", nil, carol)
		must(t, err)
		return list.Rows[0]
	}
	if row := inbox(); row["unread"] != true || row["waiting_reply"] != true {
		t.Fatalf("after the requester's reply: %v", row)
	}
	_, err = f.s.RunAction(ctx, app, "mark_read", map[string]any{"thread_id": threadID}, carol, nil)
	must(t, err)
	_, err = f.s.RunAction(ctx, app, "add_note", map[string]any{"thread_id": threadID, "body": "Secret"}, carol, nil)
	must(t, err)
	msgs, err = f.s.RunQuery(ctx, app, "thread_messages", map[string]any{"thread_id": threadID}, alice)
	must(t, err)
	for _, m := range msgs.Rows {
		if m["body"] == "Secret" {
			t.Fatal("the requester sees an internal note")
		}
	}
	mine, err := f.s.RunQuery(ctx, app, "list_threads", nil, alice)
	must(t, err)
	if mine.Rows[0]["preview"] != "Any news?" {
		t.Fatalf("requester preview: %v", mine.Rows[0]["preview"])
	}
	found, err := f.s.RunQuery(ctx, app, "list_threads", map[string]any{"q": "Secret"}, alice)
	must(t, err)
	if len(found.Rows) != 0 {
		t.Fatal("the requester finds a thread by an internal note")
	}
	assign := func(who *Identity, args map[string]any) error {
		args["id"] = threadID
		_, err := f.s.RunAction(ctx, app, "assign_thread", args, who, nil)
		return err
	}
	if err := assign(alice, map[string]any{"assignee_id": f.alice.ID}); status(err) != 403 {
		t.Fatalf("requester assign want 403, got %v", err)
	}
	if err := assign(carol, map[string]any{"assignee_id": "11111111-1111-4111-8111-111111111111"}); status(err) != 422 {
		t.Fatalf("assign outsider want 422, got %v", err)
	}
	assignee := func(want any) {
		t.Helper()
		list, err := f.s.RunQuery(ctx, app, "list_threads", nil, carol)
		must(t, err)
		if got := list.Rows[0]["assignee_id"]; got != want {
			t.Fatalf("assignee %v, want %v", got, want)
		}
	}
	must(t, assign(carol, map[string]any{"assignee_id": f.carol.ID}))
	assignee(f.carol.ID)
	_, err = f.s.RunAction(ctx, app, "unassign_thread", map[string]any{"id": threadID}, carol, nil)
	must(t, err)
	assignee(nil)
	_, err = f.s.RunAction(ctx, app, "update_thread", map[string]any{"id": threadID, "status": "closed"}, carol, nil)
	must(t, err)
	if _, err := f.s.RunAction(ctx, app, "reply", map[string]any{"thread_id": threadID, "body": "Late"}, alice, nil); status(err) != 422 {
		t.Fatalf("reply to a closed thread want 422, got %v", err)
	}
}

func TestScaffoldDashboardOps(t *testing.T) {
	f := setup(t)
	app := publishScaffold(t, f, "dash-demo", "dashboard", "")
	alice := f.ident(t, f.alice, f.wsA)
	carol := f.ident(t, f.carol, f.wsA)

	rec, err := f.s.RunAction(ctx, app, "record_signal", map[string]any{
		"label":    "High CPU",
		"category": "capacity",
		"severity": "high",
	}, carol, nil)
	must(t, err)
	sigID := rec.Rows[0]["id"].(string)

	if _, err := f.s.RunAction(ctx, app, "record_signal", map[string]any{
		"label": "Blocked", "category": "errors",
	}, alice, nil); status(err) != 403 {
		t.Fatalf("non-member record want 403, got %v", err)
	}

	if _, err := f.s.RunAction(ctx, app, "resolve_signal", map[string]any{"id": sigID}, alice, nil); status(err) != 403 {
		t.Fatalf("non-member resolve want 403, got %v", err)
	}

	if _, err := f.s.RunAction(ctx, app, "resolve_signal", map[string]any{"id": sigID}, carol, nil); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := f.s.RunAction(ctx, app, "resolve_signal", map[string]any{"id": sigID}, carol, nil); status(err) != 404 && status(err) != 422 {
		t.Fatalf("second resolve want miss, got %v", err)
	}
}

// Loading and removing sample data must leave real rows alone in every starter.
func TestScaffoldSampleDataLifecycle(t *testing.T) {
	f := setup(t)
	alice, carol := f.ident(t, f.alice, f.wsA), f.ident(t, f.carol, f.wsA)
	msg := func(n, body string, internal bool) map[string]any {
		return map[string]any{n + "_body": body, n + "_sent_at": "2026-12-01T10:00:00Z", n + "_from_customer": !internal, n + "_internal": internal, n + "_author_name": "Sam"}
	}
	thread := map[string]any{"subject": "Sample", "status": "open", "requester_name": "Sam Lee"}
	for _, m := range []map[string]any{msg("m1", "Hi", false), msg("m2", "Look", true), msg("m3", "Bye", false)} {
		for k, v := range m {
			thread[k] = v
		}
	}
	for _, c := range []struct {
		template, list, create, add string
		real, sample                map[string]any
		touch                       func(app, id string) error
	}{
		{"", "list_items", "create_item", "add_sample_item",
			map[string]any{"title": "Real"}, map[string]any{"title": "Sample", "owner_display_name": "Sam Lee"},
			func(app, id string) error {
				_, err := f.s.RunAction(ctx, app, "update_item", map[string]any{"id": id, "owner_id": f.alice.ID}, carol, nil)
				if err != nil {
					return err
				}
				// Being assigned a sample row does not let a member change it.
				if _, err := f.s.RunAction(ctx, app, "delete_item", map[string]any{"id": id}, alice, nil); err == nil {
					t.Error("default: an assigned member deleted a sample row")
				}
				return nil
			}},
		{"approvals", "list_requests", "create_request", "add_sample_request",
			map[string]any{"title": "Real", "amount": 5, "category": "other", "cost_center": "A", "needed_by": "2030-01-01"},
			map[string]any{"title": "Sample", "amount": 5, "category": "other", "cost_center": "A", "needed_by": "2030-01-01", "submitted_at": "2026-12-01T10:00:00Z", "requester_name": "Sam Lee"},
			func(app, id string) error {
				_, err := f.s.RunAction(ctx, app, "decide_request", map[string]any{"request_id": id, "decision": "approved"}, carol, nil)
				return err
			}},
		{"dashboard", "list_signals", "record_signal", "add_sample_signal",
			map[string]any{"label": "Real", "category": "errors"},
			map[string]any{"label": "Sample", "category": "errors", "observed": time.Now().UTC().Format(time.RFC3339), "operator_name": "Sam Lee"},
			func(app, id string) error {
				_, err := f.s.RunAction(ctx, app, "resolve_signal", map[string]any{"id": id}, carol, nil)
				return err
			}},
		{"inbox", "list_threads", "open_thread", "add_sample_thread",
			map[string]any{"subject": "Real", "body": "Hello"}, thread,
			func(app, id string) error {
				_, err := f.s.RunAction(ctx, app, "reply", map[string]any{"thread_id": id, "body": "Thanks"}, carol, nil)
				return err
			}},
	} {
		t.Run(c.list, func(t *testing.T) {
			app := publishScaffold(t, f, "sample-"+strings.ReplaceAll(c.list, "_", "-"), c.template, "")
			for _, a := range []struct {
				id   string
				args map[string]any
			}{{c.create, c.real}, {c.add, c.sample}} {
				_, err := f.s.RunAction(ctx, app, a.id, a.args, carol, nil)
				must(t, err)
			}
			rows := func() (ids map[bool]string, n int) {
				t.Helper()
				out, err := f.s.RunQuery(ctx, app, c.list, nil, carol)
				must(t, err)
				ids = map[bool]string{}
				for _, r := range out.Rows {
					ids[r["sample"] == true] = r["id"].(string)
				}
				return ids, len(out.Rows)
			}
			before, n := rows()
			if n != 2 || before[true] == "" || before[false] == "" {
				t.Fatalf("want one real and one sample row, got %v (%d)", before, n)
			}
			must(t, c.touch(app, before[true]))
			if _, err := f.s.RunAction(ctx, app, "remove_sample_data", nil, alice, nil); status(err) != 403 {
				t.Fatalf("member remove want 403, got %v", err)
			}
			_, err := f.s.RunAction(ctx, app, "remove_sample_data", nil, carol, nil)
			must(t, err)
			if after, n := rows(); n != 1 || after[false] != before[false] {
				t.Fatalf("after remove: %v (%d)", after, n)
			}
		})
	}
}

// The totals above the list follow the same search as the list.
func TestScaffoldApprovalsSummaryMatchesSearch(t *testing.T) {
	f := setup(t)
	app := publishScaffold(t, f, "approval-summary", "approvals", "")
	alice, carol := f.ident(t, f.alice, f.wsA), f.ident(t, f.carol, f.wsA)
	for who, title := range map[*Identity]string{alice: "Train tickets", carol: "Monitor"} {
		_, err := f.s.RunAction(ctx, app, "create_request", map[string]any{
			"title": title, "amount": 100, "category": "travel", "cost_center": "A", "needed_by": "2030-01-01",
		}, who, nil)
		must(t, err)
	}
	out, err := f.s.RunQuery(ctx, app, "queue_summary", map[string]any{"q": f.alice.Name}, carol)
	must(t, err)
	row := out.Rows[0]
	if fmt.Sprint(row["waiting_count"]) != "1" || row["oldest_title"] != "Train tickets" || row["oldest_submitted_at"] == nil ||
		!strings.Contains(fmt.Sprint(row["waiting_totals"]), "100") {
		t.Fatalf("summary for the requester's name: %v", row)
	}
}

func TestScaffoldDashboardQueries(t *testing.T) {
	f := setup(t)
	app := publishScaffold(t, f, "dash-queries", "dashboard", "")
	carol := f.ident(t, f.carol, f.wsA)
	_, err := f.s.RunAction(ctx, app, "record_signal", map[string]any{"label": "High CPU", "category": "capacity", "severity": "high"}, carol, nil)
	must(t, err)
	get := func(q string) []map[string]any {
		t.Helper()
		out, err := f.s.RunQuery(ctx, app, q, map[string]any{"days": 7}, carol)
		must(t, err)
		return out.Rows
	}
	if r := get("ops_summary")[0]; fmt.Sprint(r["open_count"], r["critical_open"], r["signal_count"]) != "1 1 1" {
		t.Fatalf("summary: %v", r)
	}
	days := get("trend_by_day")
	if len(days) != 7 || fmt.Sprint(days[6]["count"]) != "1" {
		t.Fatalf("trend: %v", days)
	}
	if r := get("breakdown_by_category"); !strings.Contains(fmt.Sprint(r), "capacity") {
		t.Fatalf("breakdown: %v", r)
	}
}
