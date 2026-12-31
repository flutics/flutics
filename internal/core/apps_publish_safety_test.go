package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func latestPublishAudit(t *testing.T, f *fixture, slug string) (outcome string, details map[string]any, httpStatus *int) {
	t.Helper()
	var raw []byte
	err := f.s.DB.QueryRow(ctx, `select outcome, details, http_status from flutics.audit_events
		where action = 'app.publish' and target_id = $1 order by id desc limit 1`, slug).
		Scan(&outcome, &raw, &httpStatus)
	must(t, err)
	details = map[string]any{}
	must(t, json.Unmarshal(raw, &details))
	return outcome, details, httpStatus
}

func TestPublishFailedMigrationAuditAndVersion(t *testing.T) {
	f := setup(t)
	slug := "pub-fail-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	v1 := fmt.Sprintf(`
manifest: 1
name: Pub Fail
slug: %s
version: 1.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug)
	pr, err := f.publish(t, f.wsA, f.owner, v1)
	must(t, err)
	v2 := fmt.Sprintf(`
manifest: 1
name: Pub Fail
slug: %s
version: 2.0.0
tables:
  issues:
    rename_from: items
    columns:
      title: { type: text, required: true }
    post_migrate:
      - "select 1/0"
    rls:
      select: "true"
      insert: "true"
`, slug)
	_, err = f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(v2), Bundle: []byte("x"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test", AllowRawSQL: true,
	})
	if err == nil || status(err) != 422 {
		t.Fatalf("want migration 422, got %v", err)
	}
	app, err := f.s.GetApp(ctx, WorkspaceID(f.wsA.ID), AppSlug(slug))
	must(t, err)
	if app.Version != pr.Version {
		t.Fatalf("current version %q, want %q", app.Version, pr.Version)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.app_versions where app_id = $1`, pr.App.ID).Scan(&n))
	if n != 1 {
		t.Fatalf("app_versions count %d, want 1", n)
	}
	outcome, details, st := latestPublishAudit(t, f, slug)
	if outcome != "error" || st == nil || *st != 422 {
		t.Fatalf("audit outcome=%q http=%v", outcome, st)
	}
	if details["from_version"] != "1.0.0" || details["to_version"] != "2.0.0" {
		t.Fatalf("from/to: %+v", details)
	}
	if details["error"] == "" {
		t.Fatal("expected error text in audit")
	}
}

func TestPublishConcurrentSameSlug(t *testing.T) {
	f := setup(t)
	slug := "pub-conc-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	v1 := fmt.Sprintf(`
manifest: 1
name: Conc
slug: %s
version: 1.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug)
	pr, err := f.publish(t, f.wsA, f.owner, v1)
	must(t, err)
	v2 := func(extra string) string {
		return fmt.Sprintf(`
manifest: 1
name: Conc
slug: %s
version: 2.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
      %s
    rls:
      select: "true"
      insert: "true"
`, slug, extra)
	}
	perms := f.perms(t, f.owner, f.wsA)
	in := func(yaml string) PublishInput {
		return PublishInput{
			WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
			ActorID: f.owner.ID, Perms: perms, Trigger: "test",
		}
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	yamls := []string{v2("note: { type: text }"), v2("tag: { type: text }")}
	for i := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = f.s.Publish(ctx, in(yamls[i]))
		}(i)
	}
	close(start)
	wg.Wait()
	ok, conflict := 0, 0
	for _, e := range errs {
		if e == nil {
			ok++
		} else if status(e) == 409 {
			conflict++
		} else {
			t.Fatalf("unexpected error: %v", e)
		}
	}
	// Timing decides whether the loser saw the winner's commit (auto-bump, ok) or the lock (409).
	if ok < 1 {
		t.Fatalf("want at least one success, got ok=%d conflict=%d errs=%v", ok, conflict, errs)
	}
	var n, distinct int
	must(t, f.s.DB.QueryRow(ctx, `select count(*), count(distinct version) from flutics.app_versions where app_id = $1`, pr.App.ID).Scan(&n, &distinct))
	if n != 1+ok || distinct != n {
		t.Fatalf("app_versions count %d (distinct %d), want %d unique", n, distinct, 1+ok)
	}
}

func TestPublishRejectsOlderExplicitVersion(t *testing.T) {
	f := setup(t)
	slug := "pub-old-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	v1 := fmt.Sprintf(`
manifest: 1
name: Old Ver
slug: %s
version: 2.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug)
	_, err := f.publish(t, f.wsA, f.owner, v1)
	must(t, err)
	vOld := fmt.Sprintf(`
manifest: 1
name: Old Ver
slug: %s
version: 1.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug)
	_, err = f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(vOld), Bundle: []byte("x"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test",
	})
	if err == nil || status(err) != 409 || !strings.Contains(err.Error(), "older than") {
		t.Fatalf("want older-version 409, got %v", err)
	}
	_, err = f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(vOld), Bundle: []byte("x"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test", DryRun: true,
	})
	if err == nil || status(err) != 409 {
		t.Fatalf("dry-run should reject older version too, got %v", err)
	}
}

func TestPublishSuccessAuditFromToVersion(t *testing.T) {
	f := setup(t)
	slug := "pub-audit-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	v1 := fmt.Sprintf(`
manifest: 1
name: Audit
slug: %s
version: 1.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug)
	_, err := f.publish(t, f.wsA, f.owner, v1)
	must(t, err)
	v2 := fmt.Sprintf(`
manifest: 1
name: Audit
slug: %s
version: 2.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
      note: { type: text }
    rls:
      select: "true"
      insert: "true"
`, slug)
	_, err = f.publish(t, f.wsA, f.owner, v2)
	must(t, err)
	outcome, details, st := latestPublishAudit(t, f, slug)
	if outcome != "ok" || st != nil {
		t.Fatalf("audit outcome=%q http=%v", outcome, st)
	}
	if details["from_version"] != "1.0.0" || details["to_version"] != "2.0.0" {
		t.Fatalf("from/to: %+v", details)
	}
}
