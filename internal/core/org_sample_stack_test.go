package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestTrimSampleStackLogUTF8Boundary(t *testing.T) {
	t.Parallel()
	// Cut falls on byte 2 of a 3-byte rune; trim advances to the next rune boundary.
	log := strings.Repeat("a", 5) + "€" + strings.Repeat("b", sampleStackLogMaxBytes-2)
	trimmed := trimSampleStackLog(log)
	if len(trimmed) > sampleStackLogMaxBytes {
		t.Fatalf("len %d > max %d", len(trimmed), sampleStackLogMaxBytes)
	}
	if !utf8.ValidString(trimmed) {
		t.Fatal("trimmed log is not valid UTF-8")
	}
	if !strings.HasSuffix(trimmed, "b") {
		t.Fatal("expected suffix preserved")
	}
}

func TestFailStaleSampleStackLogKeepsNote(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "sample_stack_stale")
	svc := New(pool, st, cfg)
	sys := org.WithSystem(context.Background())
	orgID, _ := org.ParseID("00000000-0000-0000-0000-0000000000a1")
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'stale-log','Stale','active') on conflict do nothing`, orgID.String()); err != nil {
		t.Fatal(err)
	}
	octx := org.WithContext(sys, orgID)
	old := time.Now().UTC().Add(-2 * time.Hour)
	head := strings.Repeat("x", sampleStackLogMaxBytes)
	if _, err := svc.DB.Exec(octx, `insert into flutics.org_sample_stack_jobs
		(org_id, status, skip_inbox, log, started_at) values ($1,'running',false,$2,$3)`, orgID.String(), head, old); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EnqueueOrgSampleStackJob(octx, orgID.String(), OrgSampleStackPostInput{}); err != nil {
		t.Fatal(err)
	}
	var log, status string
	if err := svc.DB.QueryRow(octx, `select status, log from flutics.org_sample_stack_jobs
		where org_id = $1 and status = 'failed' order by created_at desc limit 1`, orgID.String()).Scan(&status, &log); err != nil {
		t.Fatal(err)
	}
	if status != "failed" {
		t.Fatalf("status %q", status)
	}
	if !strings.Contains(log, sampleStackStaleFailNote) {
		t.Fatal("stale note missing from trimmed log")
	}
	if len(log) > sampleStackLogMaxBytes || !utf8.ValidString(log) {
		t.Fatalf("log len=%d valid=%v", len(log), utf8.ValidString(log))
	}
}

func TestEnqueueOrgSampleStackConcurrentPost(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "sample_stack_race")
	svc := New(pool, st, cfg)
	sys := org.WithSystem(context.Background())
	orgID, _ := org.ParseID("00000000-0000-0000-0000-0000000000a2")
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'race-post','Race','active') on conflict do nothing`, orgID.String()); err != nil {
		t.Fatal(err)
	}
	octx := org.WithContext(sys, orgID)

	const n = 16
	var wg sync.WaitGroup
	var errs atomic.Int64
	wg.Add(n)
	for range n {
		go func() {
			defer wg.Done()
			if _, err := svc.EnqueueOrgSampleStackJob(octx, orgID.String(), OrgSampleStackPostInput{}); err != nil {
				errs.Add(1)
			}
		}()
	}
	wg.Wait()
	if errs.Load() > 0 {
		t.Fatalf("%d enqueue errors", errs.Load())
	}
	var active int
	if err := svc.DB.QueryRow(octx, `select count(*) from flutics.org_sample_stack_jobs
		where org_id = $1 and status in ('queued','running')`, orgID.String()).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 1 {
		t.Fatalf("active jobs: %d want 1", active)
	}
}

func TestPatchOrgSampleStackRunningAppend(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "sample_stack_patch")
	svc := New(pool, st, cfg)
	sys := org.WithSystem(context.Background())
	orgID, _ := org.ParseID("00000000-0000-0000-0000-0000000000a3")
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'patch-run','Patch','active') on conflict do nothing`, orgID.String()); err != nil {
		t.Fatal(err)
	}
	octx := org.WithContext(sys, orgID)
	if _, err := svc.EnqueueOrgSampleStackJob(octx, orgID.String(), OrgSampleStackPostInput{}); err != nil {
		t.Fatal(err)
	}
	j, err := svc.PatchOrgSampleStackJob(octx, orgID.String(), OrgSampleStackPatchInput{Status: "running", Log: "start"})
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != "running" || j.StartedAt == nil {
		t.Fatalf("first running: %+v", j)
	}
	j2, err := svc.PatchOrgSampleStackJob(octx, orgID.String(), OrgSampleStackPatchInput{Status: "running", Log: "step2"})
	if err != nil {
		t.Fatal(err)
	}
	if j2.Status != "running" || !strings.Contains(j2.Log, "step2") {
		t.Fatalf("append: %+v", j2)
	}
	if j2.StartedAt == nil || !j2.StartedAt.Equal(*j.StartedAt) {
		t.Fatalf("started_at changed: was %v now %v", j.StartedAt, j2.StartedAt)
	}
	_, err = svc.PatchOrgSampleStackJob(octx, orgID.String(), OrgSampleStackPatchInput{Status: "done"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.PatchOrgSampleStackJob(octx, orgID.String(), OrgSampleStackPatchInput{Status: "running"})
	if !errors.Is(err, ErrSampleStackJobActive) {
		t.Fatalf("done->running: %v", err)
	}
}
