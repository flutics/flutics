package events

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

// SQSConfig configures the Amazon SQS adapter. One queue is one consumer
// group; for several independent groups fan out with SNS. Configure a redrive
// policy (dead-letter queue) on the queue for messages that keep failing.
type SQSConfig struct {
	QueueURL        string `json:"queue_url"`
	Region          string `json:"region"`
	Endpoint        string `json:"endpoint,omitempty"` // ElasticMQ / LocalStack
	AccessKeyID     string `json:"access_key_id,omitempty"`
	SecretAccessKey string `json:"secret_access_key,omitempty"`
	WaitSeconds     int32  `json:"-"` // long polling, default 10
	Visibility      int32  `json:"-"` // seconds, default 60
}

// SQS implements Queue on Amazon SQS (standard or FIFO queues).
type SQS struct {
	cfg    SQSConfig
	client *sqs.Client
}

// NewSQS builds the client. Without static keys it uses the default AWS
// credential chain (ECS task role, IMDS, environment).
func NewSQS(c SQSConfig) (*SQS, error) {
	if c.WaitSeconds == 0 {
		c.WaitSeconds = 10
	}
	if c.Visibility == 0 {
		c.Visibility = 60
	}
	opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(c.Region), awsconfig.WithHTTPClient(&http.Client{Timeout: time.Duration(c.WaitSeconds+10) * time.Second})}
	if c.AccessKeyID != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(c.AccessKeyID, c.SecretAccessKey, "")))
	}
	ac, err := awsconfig.LoadDefaultConfig(context.Background(), opts...)
	if err != nil {
		return nil, err
	}
	cl := sqs.NewFromConfig(ac, func(o *sqs.Options) {
		if c.Endpoint != "" {
			o.BaseEndpoint = aws.String(strings.TrimRight(c.Endpoint, "/"))
		}
	})
	return &SQS{cfg: c, client: cl}, nil
}

func (q *SQS) Kind() string { return KindSQS }

func (q *SQS) Publish(ctx context.Context, ev Event) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	in := &sqs.SendMessageInput{QueueUrl: aws.String(q.cfg.QueueURL), MessageBody: aws.String(string(b)),
		MessageAttributes: map[string]types.MessageAttributeValue{"type": {DataType: aws.String("String"), StringValue: aws.String(ev.Type)}}}
	if strings.HasSuffix(q.cfg.QueueURL, ".fifo") {
		in.MessageGroupId = aws.String(ev.WorkspaceID)
		in.MessageDeduplicationId = aws.String(ev.ID)
	}
	_, err = q.client.SendMessage(ctx, in)
	return err
}

// Consume long-polls the queue. Successful deliveries are deleted; failed ones
// become visible again after a backoff. ApproximateReceiveCount is the attempt.
func (q *SQS) Consume(ctx context.Context, _ string, h Handler) error {
	for ctx.Err() == nil {
		out, err := q.client.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{QueueUrl: aws.String(q.cfg.QueueURL), MaxNumberOfMessages: 10,
			WaitTimeSeconds: q.cfg.WaitSeconds, VisibilityTimeout: q.cfg.Visibility,
			MessageSystemAttributeNames: []types.MessageSystemAttributeName{types.MessageSystemAttributeNameApproximateReceiveCount}})
		if err != nil {
			if ctx.Err() == nil {
				sleep(ctx, 2*time.Second)
			}
			continue
		}
		for _, m := range out.Messages {
			attempt, _ := strconv.Atoi(m.Attributes[string(types.MessageSystemAttributeNameApproximateReceiveCount)])
			if attempt == 0 {
				attempt = 1
			}
			var ev Event
			if err := json.Unmarshal([]byte(aws.ToString(m.Body)), &ev); err != nil {
				q.del(ctx, m.ReceiptHandle) // poison message
				continue
			}
			if err := h(ctx, Delivery{Event: ev, Attempt: attempt}); err != nil {
				if attempt >= MaxDeliveries {
					q.del(ctx, m.ReceiptHandle)
					continue
				}
				q.client.ChangeMessageVisibility(ctx, &sqs.ChangeMessageVisibilityInput{QueueUrl: aws.String(q.cfg.QueueURL),
					ReceiptHandle: m.ReceiptHandle, VisibilityTimeout: int32(backoff(attempt).Seconds())})
				continue
			}
			q.del(ctx, m.ReceiptHandle)
		}
	}
	return ctx.Err()
}

func (q *SQS) del(ctx context.Context, rh *string) {
	q.client.DeleteMessage(context.WithoutCancel(ctx), &sqs.DeleteMessageInput{QueueUrl: aws.String(q.cfg.QueueURL), ReceiptHandle: rh})
}

func (q *SQS) Check(ctx context.Context) error {
	_, err := q.client.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: aws.String(q.cfg.QueueURL),
		AttributeNames: []types.QueueAttributeName{types.QueueAttributeNameApproximateNumberOfMessages}})
	return err
}

func (q *SQS) Close() error { return nil }
