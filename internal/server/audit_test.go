package server

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func TestAuditEndpointRequiresAdmin(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	if st := member.do("GET", "/api/v1/workspaces/ws-a/audit", nil, nil); st != 403 {
		t.Fatalf("member audit: want 403, got %d", st)
	}
	admin := e.login("admin")
	var out map[string]any
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/audit?event=auth.login&limit=5", nil, &out); st != 200 {
		t.Fatalf("admin audit: want 200, got %d", st)
	}
	if out["items"] == nil {
		t.Fatalf("expected items in response: %v", out)
	}
}

func TestAuditExportRequiresAdmin(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	if st := member.do("GET", "/api/v1/workspaces/ws-a/audit/export?format=csv", nil, nil); st != 403 {
		t.Fatalf("member export: want 403, got %d", st)
	}
	admin := e.login("admin")
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/audit/export?format=csv", nil, nil); st != 200 {
		t.Fatalf("admin export: want 200, got %d", st)
	}
}

func TestAuditExportMatchesListFilters(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	const action = "test.audit.handler.sync"
	mid := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	from := mid.Add(-time.Hour).Format(time.RFC3339)
	to := mid.Add(time.Hour).Format(time.RFC3339)

	_, err := e.svc.DB.Exec(ctx, `insert into flutics.audit_events(actor_kind, actor_id, workspace_id, action, ts, details)
		values ('user', $1, $2, $3, $4, '{"actor_name":"alice"}'::jsonb),
		       ('user', $1, $2, $3, $5, '{"actor_name":"alice"}'::jsonb),
		       ('user', $1, $2, 'other.event', $4, '{"actor_name":"alice"}'::jsonb),
		       ('user', $1, $2, $3, $6, '{"actor_name":"bob"}'::jsonb)`,
		e.users["member"].ID, e.wsA.ID, action, mid, mid.Add(10*time.Minute), mid.Add(-48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	q := fmt.Sprintf("event=%s&actor=alice&from=%s&to=%s&limit=50",
		action, from, to)
	var list struct {
		Items []struct {
			ID     int64  `json:"id"`
			Action string `json:"action"`
			Actor  string `json:"actor"`
			At     string `json:"at"`
		} `json:"items"`
	}
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/audit?"+q, nil, &list); st != 200 {
		t.Fatalf("list: %d", st)
	}
	if len(list.Items) != 2 {
		t.Fatalf("list items: %d, want 2", len(list.Items))
	}

	resp := admin.req("GET", "/api/v1/workspaces/ws-a/audit/export?format=csv&"+q, nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("export: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	csvRows := readAuditCSV(t, body)
	if len(csvRows) != len(list.Items) {
		t.Fatalf("export rows %d != list %d", len(csvRows), len(list.Items))
	}
	for _, item := range list.Items {
		if !csvHasAuditRow(csvRows, item.At, item.Actor, item.Action) {
			t.Fatalf("export missing list row: %+v", item)
		}
	}
	for _, row := range csvRows {
		if row[3] != action {
			t.Fatalf("export row with wrong action: %s", row[3])
		}
		if !strings.EqualFold(row[1], "alice") {
			t.Fatalf("export row with wrong actor: %s", row[1])
		}
	}
}

func readAuditCSV(t *testing.T, body []byte) [][]string {
	t.Helper()
	raw := body
	if bytes.HasPrefix(body, []byte("\xef\xbb\xbf")) {
		raw = body[3:]
	}
	r := csv.NewReader(bytes.NewReader(raw))
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 1 {
		t.Fatal("empty csv")
	}
	return rows[1:]
}

func csvHasAuditRow(rows [][]string, atISO, actor, action string) bool {
	listAt := parseAuditTime(atISO)
	for _, row := range rows {
		rowAt := parseAuditTime(row[0])
		if rowAt.Equal(listAt) && strings.EqualFold(row[1], actor) && row[3] == action {
			return true
		}
	}
	return false
}

func parseAuditTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
