package events

import (
	"context"
	"errors"
)

// PubSubConfig configures Google Cloud Pub/Sub (not implemented in this build).
type PubSubConfig struct {
	ProjectID       string `json:"project_id"`
	Topic           string `json:"topic"`
	Subscription    string `json:"subscription"`
	CredentialsJSON string `json:"credentials_json,omitempty"` // service account key; empty = workload identity
}

// ServiceBusConfig configures Azure Service Bus (not implemented in this build).
type ServiceBusConfig struct {
	ConnectionString string `json:"connection_string,omitempty"`
	Queue            string `json:"queue"`
}

// ErrNotImplemented is returned by adapters that are declared but not built in.
var ErrNotImplemented = errors.New("this queue adapter is not available in this build")

// PubSub is a placeholder for a cloud.google.com/go/pubsub adapter:
// Publish -> topic.Publish (attribute "type"); Consume -> subscription.Receive
// with Ack on success and Nack on error; Attempt from DeliveryAttempt (requires a
// dead-letter policy on the subscription).
type PubSub struct{ cfg PubSubConfig }

func NewPubSub(c PubSubConfig) (*PubSub, error) { return &PubSub{cfg: c}, nil }

func (p *PubSub) Kind() string                                   { return KindPubSub }
func (p *PubSub) Publish(context.Context, Event) error           { return ErrNotImplemented }
func (p *PubSub) Consume(context.Context, string, Handler) error { return ErrNotImplemented }
func (p *PubSub) Check(context.Context) error                    { return ErrNotImplemented }
func (p *PubSub) Close() error                                   { return nil }

// ServiceBus is a placeholder for an azservicebus adapter:
// Publish -> Sender.SendMessage (ApplicationProperties["type"]); Consume ->
// Receiver.ReceiveMessages with CompleteMessage on success and AbandonMessage on
// error; Attempt from DeliveryCount (dead-lettering after MaxDeliveryCount).
type ServiceBus struct{ cfg ServiceBusConfig }

func NewServiceBus(c ServiceBusConfig) (*ServiceBus, error) { return &ServiceBus{cfg: c}, nil }

func (s *ServiceBus) Kind() string                                   { return KindServiceBus }
func (s *ServiceBus) Publish(context.Context, Event) error           { return ErrNotImplemented }
func (s *ServiceBus) Consume(context.Context, string, Handler) error { return ErrNotImplemented }
func (s *ServiceBus) Check(context.Context) error                    { return ErrNotImplemented }
func (s *ServiceBus) Close() error                                   { return nil }
