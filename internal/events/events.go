// Package events is Meadow's event bus. Apps and the platform publish events
// (app.published, record.inserted, deal.won, ...) to a Queue; the Bus consumes
// them and fans each one out to the registered consumers (the Postgres event
// persister, the automation worker and the outbound webhook subscriber).
//
// Delivery is at-least-once: a consumer error leaves the message on the queue
// for redelivery, so consumers must be idempotent (they key their work on the
// event id). Adapters: in-process (default), Redis Streams (also ElastiCache),
// Amazon SQS. Google Pub/Sub and Azure Service Bus are stubs.
package events

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Actor is who caused an event.
type Actor struct {
	ID    string `json:"id,omitempty"`
	Email string `json:"email,omitempty"`
	Kind  string `json:"kind,omitempty"` // user | automation | system | token
}

// Event is the envelope carried by every queue.
type Event struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspace_id"`
	AppID       string          `json:"app_id,omitempty"`
	App         string          `json:"app,omitempty"` // app slug
	Type        string          `json:"type"`
	Payload     json.RawMessage `json:"payload"`
	Actor       Actor           `json:"actor"`
	CreatedAt   time.Time       `json:"created_at"`
	// Depth counts automation hops (an automation's action emitting another
	// event); the automation worker stops at MaxDepth to break loops.
	Depth       int    `json:"depth,omitempty"`
	CausationID string `json:"causation_id,omitempty"`
}

// MaxDepth limits automation chains.
const MaxDepth = 5

// Delivery is one attempt at handling an event.
type Delivery struct {
	Event   Event
	Attempt int // 1 for the first delivery
}

// Handler processes a delivery. Returning an error asks the queue to redeliver.
type Handler func(ctx context.Context, d Delivery) error

// Queue is the transport. Each event is delivered to one worker per consumer
// group; the Bus uses a single group and fans out in process.
type Queue interface {
	Kind() string
	Publish(ctx context.Context, ev Event) error
	// Consume blocks, delivering events for group to h until ctx is cancelled.
	Consume(ctx context.Context, group string, h Handler) error
	// Check verifies connectivity (and, where cheap, permissions).
	Check(ctx context.Context) error
	Close() error
}

// MaxDeliveries is how often a queue redelivers a failing event before it
// drops it (Redis, in-process) or leaves it to the SQS redrive policy.
const MaxDeliveries = 5

// Queue kinds.
const (
	KindInProcess  = "inprocess"
	KindRedis      = "redis"
	KindSQS        = "sqs"
	KindPubSub     = "pubsub"
	KindServiceBus = "servicebus"
)

// Config selects and configures a queue adapter.
type Config struct {
	Kind       string           `json:"kind"`
	Redis      RedisConfig      `json:"redis"`
	SQS        SQSConfig        `json:"sqs"`
	PubSub     PubSubConfig     `json:"pubsub"`
	ServiceBus ServiceBusConfig `json:"servicebus"`
}

// Validate checks required fields for the selected adapter.
func (c Config) Validate() error {
	switch c.Kind {
	case "", KindInProcess:
	case KindRedis:
		if strings.TrimSpace(c.Redis.Addr) == "" {
			return errors.New("redis address is required (host:port)")
		}
	case KindSQS:
		if !strings.HasPrefix(c.SQS.QueueURL, "https://") && !strings.HasPrefix(c.SQS.QueueURL, "http://") {
			return errors.New("queue URL is required")
		}
		if c.SQS.Region == "" {
			return errors.New("region is required")
		}
		if (c.SQS.AccessKeyID == "") != (c.SQS.SecretAccessKey == "") {
			return errors.New("set both access key id and secret access key, or neither to use the default AWS credential chain")
		}
	case KindPubSub:
		if c.PubSub.ProjectID == "" || c.PubSub.Topic == "" {
			return errors.New("project id and topic are required")
		}
	case KindServiceBus:
		if c.ServiceBus.ConnectionString == "" || c.ServiceBus.Queue == "" {
			return errors.New("connection string and queue are required")
		}
	default:
		return fmt.Errorf("unknown queue %q", c.Kind)
	}
	return nil
}

// Open builds the adapter for a config.
func Open(c Config) (Queue, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	switch c.Kind {
	case KindRedis:
		return NewRedis(c.Redis)
	case KindSQS:
		return NewSQS(c.SQS)
	case KindPubSub:
		return NewPubSub(c.PubSub)
	case KindServiceBus:
		return NewServiceBus(c.ServiceBus)
	default:
		return NewInProcess(), nil
	}
}

// NewID returns a random UUIDv4 string.
func NewID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// Match reports whether an event type matches a pattern: "*", an exact type,
// or a prefix wildcard like "deal.*" or "record.*".
func Match(pattern, typ string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "*" || pattern == typ {
		return true
	}
	if p, ok := strings.CutSuffix(pattern, ".*"); ok {
		return strings.HasPrefix(typ, p+".")
	}
	return false
}

func backoff(attempt int) time.Duration {
	d := time.Duration(1<<min(attempt, 6)) * 250 * time.Millisecond
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}
