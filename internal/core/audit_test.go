package core

import (
	"context"
	"testing"
)

func TestAuditPersistsIPAndCorrelation(t *testing.T) {
	f := setup(t)
	ctx := WithRequestMeta(context.Background(), RequestMeta{
		CorrelationID: "corr-test-1",
		IP:            "203.0.113.10",
		ActorKind:     "session",
	})
	f.s.Audit(ctx, f.wsA.ID, f.alice.ID, "", "auth.login", f.alice.Email, nil)

	var ip, corr string
	err := f.s.DB.QueryRow(ctx, `select coalesce(ip,''), coalesce(request_id,'') from flutics.audit_events where action = 'auth.login' order by id desc limit 1`).Scan(&ip, &corr)
	if err != nil {
		t.Fatal(err)
	}
	if ip != "203.0.113.10" || corr != "corr-test-1" {
		t.Fatalf("got ip=%q corr=%q", ip, corr)
	}
}

func TestListAuditFilterByEvent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.s.Audit(ctx, f.wsA.ID, f.alice.ID, "", "token.create", "cli", nil)
	f.s.Audit(ctx, f.wsA.ID, f.alice.ID, "", "auth.logout", "", nil)

	items, _, err := f.s.ListAudit(ctx, AuditFilter{WorkspaceID: f.wsA.ID, Action: "token.create", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Action != "token.create" {
		t.Fatalf("items %v", items)
	}
}
