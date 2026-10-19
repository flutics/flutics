package cluster_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/cluster"
	"github.com/meadow-platform/meadow/internal/testdb"
)

var ctx = context.Background()

// Many instances race for the same due job: exactly one wins each run.
func TestJobClaimedByOneInstance(t *testing.T) {
	pool, _, _ := testdb.Open(t, "cluster")
	pool.Exec(ctx, `delete from meadow.jobs`)
	job := cluster.Job{Name: "race", Every: time.Hour}
	var wins atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := &cluster.Scheduler{Node: cluster.New(pool, "", "test", nil)}
			if ok, err := s.Claim(ctx, job); err != nil {
				t.Error(err)
			} else if ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d instances ran the job", wins.Load())
	}
}

func TestHeartbeatAndNotify(t *testing.T) {
	pool, _, _ := testdb.Open(t, "cluster")
	a, b := cluster.New(pool, "i-a", "1", nil), cluster.New(pool, "i-b", "1", nil)
	a.Beat(ctx)
	b.Beat(ctx)
	if n, _ := cluster.Active(ctx, pool, 0); n < 2 {
		t.Fatalf("active %d", n)
	}
	got := make(chan string, 4)
	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go b.Listen(lctx, pool, map[string]func(string){cluster.ChanSettings: func(p string) { got <- p }})
	deadline := time.After(5 * time.Second)
	for {
		cluster.Notify(ctx, pool, cluster.ChanSettings, "storage")
		select {
		case p := <-got:
			if p != "storage" {
				t.Fatalf("payload %q", p)
			}
			return
		case <-time.After(100 * time.Millisecond):
		case <-deadline:
			t.Fatal("no notification")
		}
	}
}
