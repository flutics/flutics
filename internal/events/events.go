// Package events is Flutics's small event log pipeline. The platform publishes
// events (app.published, app.deleted, action.executed) to a Queue; the Bus
// consumes them and hands each one to the registered consumers (today: the
// Postgres persister behind the admin Events page).
//
// Two queues ship: the Postgres outbox (default; durable, transactional,
// shared by every server instance) and an in-process queue (tests,
// FLUTICS_EVENTS=inprocess). The interface is kept small so another transport
// (Redis Streams, SQS, ...) can be added without touching publishers or
// consumers. Delivery is at-least-once; consumers key on the event id.
package events

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Actor is who caused an event.
type Actor struct {
	ID    string `json:"id,omitempty"`
	Email string `json:"email,omitempty"`
	Kind  string `json:"kind,omitempty"` // user | token | system
}

// EventWebhook is an HTTP delivery to run after the outbox event commits.
type EventWebhook struct {
	Method            string            `json:"method"`
	URL               string            `json:"url"`
	Headers           map[string]string `json:"headers,omitempty"`
	Body              []byte            `json:"body,omitempty"`
	Sign              string            `json:"sign,omitempty"`
	SecretSlots       map[string]string `json:"secret_slots,omitempty"`        // marker -> secret name
	SecretSlotContext map[string]string `json:"secret_slot_context,omitempty"` // marker -> url|json|header
	AppSlug           string            `json:"app_slug,omitempty"`
	ActionID          string            `json:"action_id,omitempty"`
	CorrelationID     string            `json:"correlation_id,omitempty"`
	Optional          bool              `json:"optional,omitempty"` // skip when a referenced secret is unset
}

// EventDelivery optional side effects for an outbox row (Phase 3).
type EventDelivery struct {
	Webhook *EventWebhook `json:"webhook,omitempty"`
}

// Event is the envelope carried by the queue.
type Event struct {
	ID          string          `json:"id"`
	OrgID       string          `json:"org_id,omitempty"`
	WorkspaceID string          `json:"workspace_id"`
	AppID       string          `json:"app_id,omitempty"`
	App         string          `json:"app,omitempty"` // app slug
	Type        string          `json:"type"`
	Payload     json.RawMessage `json:"payload"`
	Actor       Actor           `json:"actor"`
	CreatedAt   time.Time       `json:"created_at"`
	Delivery    *EventDelivery  `json:"delivery,omitempty"`
}

// Delivery is one attempt at handling an event.
type Delivery struct {
	Event   Event
	Attempt int // 1 for the first delivery
}

// Handler processes a delivery. Returning an error asks the queue to redeliver.
type Handler func(ctx context.Context, d Delivery) error

// Queue is the transport.
type Queue interface {
	Kind() string
	Publish(ctx context.Context, ev Event) error
	// Consume blocks, delivering events to h until ctx is cancelled.
	Consume(ctx context.Context, h Handler) error
	Close() error
}

// MaxDeliveries is how often a failing event is redelivered before it is dropped.
const MaxDeliveries = 5

// NewID returns a random UUIDv4 string.
func NewID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// outboxSchedule is the wait after each failed outbox delivery (index =
// attempt-1). Webhook receivers go down for deploys and incidents, so the
// durable queue keeps trying for about 7.5 hours before dead-lettering (which
// stays redrivable). The in-process queue keeps the short MaxDeliveries/backoff.
var outboxSchedule = []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour}

// OutboxMaxDeliveries is the number of outbox deliveries before dead-lettering.
var OutboxMaxDeliveries = len(outboxSchedule) + 1

func outboxBackoff(attempt int) time.Duration {
	return outboxSchedule[min(max(attempt, 1), len(outboxSchedule))-1]
}

func backoff(attempt int) time.Duration {
	d := time.Duration(1<<min(attempt, 6)) * 250 * time.Millisecond
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}
