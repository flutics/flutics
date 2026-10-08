package events

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// suite publishes events and checks that every one is delivered, that a failing
// handler gets a redelivery with a higher attempt number, and that unrelated
// events are not duplicated.
func suite(t *testing.T, q Queue, group string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := q.Check(ctx); err != nil {
		t.Fatalf("check: %v", err)
	}
	var mu sync.Mutex
	seen := map[string]int{}
	attempts := map[string][]int{}
	done := make(chan struct{})
	var once sync.Once
	cctx, stop := context.WithCancel(ctx)
	defer stop()
	go q.Consume(cctx, group, func(_ context.Context, d Delivery) error {
		mu.Lock()
		defer mu.Unlock()
		attempts[d.Event.ID] = append(attempts[d.Event.ID], d.Attempt)
		if d.Event.Type == "test.flaky" && d.Attempt == 1 {
			return context.DeadlineExceeded // ask for redelivery
		}
		seen[d.Event.ID]++
		if len(seen) == 4 {
			once.Do(func() { close(done) })
		}
		return nil
	})
	time.Sleep(300 * time.Millisecond) // let the consumer group attach
	ids := []string{}
	for i, typ := range []string{"deal.won", "record.inserted", "test.flaky", "app.published"} {
		ev := Event{ID: NewID(), WorkspaceID: "ws", Type: typ, Payload: json.RawMessage(`{"n":` + string(rune('0'+i)) + `}`), CreatedAt: time.Now()}
		if err := q.Publish(ctx, ev); err != nil {
			t.Fatalf("publish: %v", err)
		}
		ids = append(ids, ev.ID)
	}
	select {
	case <-done:
	case <-ctx.Done():
		mu.Lock()
		t.Fatalf("timed out; seen=%v attempts=%v", seen, attempts)
	}
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for _, id := range ids {
		if seen[id] != 1 {
			t.Errorf("event %s handled %d times (attempts %v)", id, seen[id], attempts[id])
		}
	}
	flaky := attempts[ids[2]]
	if len(flaky) < 2 || flaky[0] != 1 || flaky[len(flaky)-1] < 2 {
		t.Errorf("flaky event attempts = %v, want a redelivery with attempt >= 2", flaky)
	}
}

func TestInProcess(t *testing.T) { suite(t, NewInProcess(), "meadow") }

func reachable(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// TestRedis runs against a real Redis (MEADOW_TEST_REDIS_ADDR, default 127.0.0.1:6379).
func TestRedis(t *testing.T) {
	addr := os.Getenv("MEADOW_TEST_REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	if !reachable(addr) {
		t.Skipf("no redis at %s", addr)
	}
	q, err := NewRedis(RedisConfig{Addr: addr, Stream: "meadow:test:" + NewID()[:8], ClaimIdle: 300 * time.Millisecond, Block: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer q.rdb.Del(context.Background(), q.cfg.Stream)
	defer q.Close()
	suite(t, q, "meadow")
}

// TestSQS runs against an SQS-compatible endpoint such as ElasticMQ
// (MEADOW_TEST_SQS_ENDPOINT, default http://127.0.0.1:9324).
func TestSQS(t *testing.T) {
	ep := os.Getenv("MEADOW_TEST_SQS_ENDPOINT")
	if ep == "" {
		ep = "http://127.0.0.1:9324"
	}
	if !reachable(ep[len("http://"):]) {
		t.Skipf("no SQS endpoint at %s", ep)
	}
	boot, err := NewSQS(SQSConfig{QueueURL: ep + "/000000000000/bootstrap", Region: "us-east-1", Endpoint: ep, AccessKeyID: "x", SecretAccessKey: "x"})
	if err != nil {
		t.Fatal(err)
	}
	name := "meadow-test-" + NewID()[:8]
	out, err := boot.client.CreateQueue(context.Background(), &sqs.CreateQueueInput{QueueName: aws.String(name)})
	if err != nil {
		t.Fatal(err)
	}
	defer boot.client.DeleteQueue(context.Background(), &sqs.DeleteQueueInput{QueueUrl: out.QueueUrl})
	q, _ := NewSQS(SQSConfig{QueueURL: *out.QueueUrl, Region: "us-east-1", Endpoint: ep, AccessKeyID: "x", SecretAccessKey: "x", WaitSeconds: 1, Visibility: 5})
	suite(t, q, "")
}

func TestStubsAndConfig(t *testing.T) {
	for _, c := range []Config{{Kind: KindPubSub, PubSub: PubSubConfig{ProjectID: "p", Topic: "t"}}, {Kind: KindServiceBus, ServiceBus: ServiceBusConfig{ConnectionString: "x", Queue: "q"}}} {
		q, err := Open(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := q.Check(context.Background()); err != ErrNotImplemented {
			t.Fatalf("%s: %v", c.Kind, err)
		}
	}
	if err := (Config{Kind: KindRedis}).Validate(); err == nil {
		t.Fatal("redis without address must fail")
	}
	if err := (Config{Kind: "kafka"}).Validate(); err == nil {
		t.Fatal("unknown kind must fail")
	}
	rc, err := ParseRedisURL("rediss://default:tok@cache.abc.use1.cache.amazonaws.com:6379/2")
	if err != nil || !rc.TLS || rc.Password != "tok" || rc.Username != "default" || rc.DB != 2 {
		t.Fatalf("%+v %v", rc, err)
	}
	if !Match("deal.*", "deal.won") || Match("deal.*", "dealer.won") || !Match("*", "x.y") || Match("deal.won", "deal.lost") {
		t.Fatal("match")
	}
}

func TestBusFanOutAndSwitch(t *testing.T) {
	b := NewBus(NewInProcess())
	var mu sync.Mutex
	got := map[string][]string{}
	failOnce := map[string]bool{}
	for _, name := range []string{"persister", "automations"} {
		name := name
		b.Register(name, func(_ context.Context, ev Event, attempt int) error {
			mu.Lock()
			defer mu.Unlock()
			if name == "automations" && ev.Type == "x.fail" && !failOnce[ev.ID] {
				failOnce[ev.ID] = true
				return context.Canceled
			}
			got[name] = append(got[name], ev.Type)
			return nil
		})
	}
	ctx := context.Background()
	b.Start(ctx)
	b.Publish(ctx, Event{WorkspaceID: "w", Type: "a.one"})
	b.Publish(ctx, Event{WorkspaceID: "w", Type: "x.fail"})
	b.Switch(ctx, NewInProcess())
	b.Publish(ctx, Event{WorkspaceID: "w", Type: "b.two"})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got["automations"])
		mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	b.Stop()
	mu.Lock()
	defer mu.Unlock()
	if len(got["automations"]) != 3 {
		t.Fatalf("automations got %v", got["automations"])
	}
	// The persister saw x.fail twice (redelivery after the automation error); consumers dedupe by id.
	if len(got["persister"]) < 3 {
		t.Fatalf("persister got %v", got["persister"])
	}
	if _, err := b.Publish(ctx, Event{Type: "no.workspace"}); err == nil {
		t.Fatal("missing workspace must fail")
	}
}
