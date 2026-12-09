package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Queued is one message taken from a queue.
type Queued struct {
	Body    string `json:"Body"`
	Receipt string `json:"ReceiptHandle"`
	// Attributes are the message's own, which is where SNS puts a
	// message's attributes when it delivers the message raw.
	Attributes map[string]struct {
		StringValue string
	} `json:"MessageAttributes"`
}

// Queue is the handful of SQS calls an adapter makes. Adapters are
// written against it so their tests can stand a fake in AWS's place.
type Queue interface {
	CreateQueue(ctx context.Context, name string, attributes map[string]string) (url string, err error)
	QueueARN(ctx context.Context, url string) (string, error)
	ReceiveMessages(ctx context.Context, url string, waitSeconds int) ([]Queued, error)
	DeleteMessages(ctx context.Context, url string, receipts []string) error
	DeleteQueue(ctx context.Context, url string) error
}

// SQS is AWS JSON 1.0 under the target prefix AmazonSQS, and signs as
// "sqs".
func (c *Client) queues(ctx context.Context, op string, in, out any) error {
	return c.JSON(ctx, c.Settings.SQS, "sqs", "application/x-amz-json-1.0", "AmazonSQS."+op, op, in, out)
}

// CreateQueue creates a queue and returns its URL.
func (c *Client) CreateQueue(ctx context.Context, name string, attributes map[string]string) (string, error) {
	var out struct {
		URL string `json:"QueueUrl"`
	}
	err := c.queues(ctx, "CreateQueue", map[string]any{"QueueName": name, "Attributes": attributes}, &out)
	return out.URL, err
}

// QueueARN asks a queue for its ARN.
func (c *Client) QueueARN(ctx context.Context, url string) (string, error) {
	var out struct{ Attributes map[string]string }
	err := c.queues(ctx, "GetQueueAttributes", map[string]any{"QueueUrl": url, "AttributeNames": []string{"QueueArn"}}, &out)
	if err == nil && out.Attributes["QueueArn"] == "" {
		err = errors.New("GetQueueAttributes: the answer has no QueueArn")
	}
	return out.Attributes["QueueArn"], err
}

// ReceiveMessages long-polls a queue for up to ten messages.
func (c *Client) ReceiveMessages(ctx context.Context, url string, waitSeconds int) ([]Queued, error) {
	var out struct{ Messages []Queued }
	err := c.queues(ctx, "ReceiveMessage", map[string]any{
		"QueueUrl": url, "MaxNumberOfMessages": 10, "WaitTimeSeconds": waitSeconds, "MessageAttributeNames": []string{"All"},
	}, &out)
	return out.Messages, err
}

// DeleteMessages deletes what was received, by receipt.
func (c *Client) DeleteMessages(ctx context.Context, url string, receipts []string) error {
	entries := make([]map[string]string, len(receipts))
	for i, receipt := range receipts {
		entries[i] = map[string]string{"Id": fmt.Sprintf("m%d", i), "ReceiptHandle": receipt}
	}
	var out struct {
		Failed []struct{ Code, Message string }
	}
	if err := c.queues(ctx, "DeleteMessageBatch", map[string]any{"QueueUrl": url, "Entries": entries}, &out); err != nil {
		return err
	}
	if len(out.Failed) > 0 {
		return &Error{Op: "DeleteMessageBatch", Code: out.Failed[0].Code, Message: out.Failed[0].Message, Status: http.StatusOK}
	}
	return nil
}

// DeleteQueue deletes a queue.
func (c *Client) DeleteQueue(ctx context.Context, url string) error {
	return c.queues(ctx, "DeleteQueue", map[string]string{"QueueUrl": url}, nil)
}

// QueuePolicy lets one sender, and nothing else, send to a queue: the
// rule or the topic with the ARN source, speaking for service. The
// queue's ARN is needed before the queue exists; it is the source's with
// the service and resource changed, both being in the caller's account
// and region.
func QueuePolicy(service, source, queue string) string {
	resource := "*"
	if parts := strings.SplitN(source, ":", 6); len(parts) == 6 {
		resource = strings.Join([]string{parts[0], parts[1], "sqs", parts[3], parts[4], queue}, ":")
	}
	policy, _ := json.Marshal(map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{{
			"Sid":       "evic",
			"Effect":    "Allow",
			"Principal": map[string]string{"Service": service},
			"Action":    "sqs:SendMessage",
			"Resource":  resource,
			"Condition": map[string]any{"ArnEquals": map[string]string{"aws:SourceArn": source}},
		}},
	})
	return string(policy)
}
