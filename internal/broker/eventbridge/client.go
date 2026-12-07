package eventbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// maxWait is SQS's longest long poll, in seconds.
const maxWait = 20

// api is the handful of EventBridge and SQS calls the adapter makes. The
// adapter is written against it so its tests can stand a fake in AWS's
// place.
type api interface {
	PutRule(ctx context.Context, bus, name, pattern string) (arn string, err error)
	PutTargets(ctx context.Context, bus, rule, id, queueARN string) error
	RemoveTargets(ctx context.Context, bus, rule, id string) error
	DeleteRule(ctx context.Context, bus, rule string) error
	PutEvent(ctx context.Context, bus, source, detailType, detail string) error
	CreateQueue(ctx context.Context, name string, attributes map[string]string) (url string, err error)
	QueueARN(ctx context.Context, url string) (string, error)
	ReceiveMessages(ctx context.Context, url string, waitSeconds int) ([]queued, error)
	DeleteMessages(ctx context.Context, url string, receipts []string) error
	DeleteQueue(ctx context.Context, url string) error
}

// queued is one message taken from the queue.
type queued struct {
	Body    string `json:"Body"`
	Receipt string `json:"ReceiptHandle"`
}

// apiError is AWS refusing a call.
type apiError struct {
	Op      string
	Code    string
	Message string
	Status  int
}

func (e *apiError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s: %s (HTTP %d)", e.Op, e.Code, e.Status)
	}
	return fmt.Sprintf("%s: %s: %s", e.Op, e.Code, e.Message)
}

// gone reports an error that says the thing is not there, which to a
// clean-up is the same as having removed it.
func gone(err error) bool {
	var refused *apiError
	if !errors.As(err, &refused) {
		return false
	}
	switch refused.Code {
	case "ResourceNotFoundException", "QueueDoesNotExist", "AWS.SimpleQueueService.NonExistentQueue":
		return true
	}
	return false
}

// client speaks the two services' JSON protocols over signed HTTPS.
type client struct {
	settings settings
	http     *http.Client
	now      func() time.Time
}

func newClient(s settings) (*client, error) {
	httpClient, err := s.httpClient()
	if err != nil {
		return nil, err
	}
	return &client{settings: s, http: httpClient, now: time.Now}, nil
}

// EventBridge is AWS JSON 1.1 under the target prefix AWSEvents and signs
// as "events"; SQS is AWS JSON 1.0 under AmazonSQS and signs as "sqs".
func (c *client) events(ctx context.Context, op string, in, out any) error {
	return c.call(ctx, c.settings.events, "events", "application/x-amz-json-1.1", "AWSEvents."+op, op, in, out)
}

func (c *client) queues(ctx context.Context, op string, in, out any) error {
	return c.call(ctx, c.settings.sqs, "sqs", "application/x-amz-json-1.0", "AmazonSQS."+op, op, in, out)
}

func (c *client) call(ctx context.Context, endpoint, service, contentType, target, op string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Amz-Target", target)
	sign(req, body, c.settings, service, c.now())
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if resp.StatusCode >= 300 {
		return refusal(op, resp.StatusCode, raw)
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s: reading the answer: %w", op, err)
	}
	return nil
}

// refusal reads a JSON-protocol error: the code is the part of __type
// after any "#".
func refusal(op string, status int, raw []byte) error {
	var body struct {
		Type    string `json:"__type"`
		Message string `json:"message"`
		Upper   string `json:"Message"`
	}
	_ = json.Unmarshal(raw, &body)
	code := body.Type
	if i := strings.LastIndex(code, "#"); i >= 0 {
		code = code[i+1:]
	}
	if code == "" {
		code = http.StatusText(status)
	}
	return &apiError{Op: op, Code: code, Message: first(body.Message, body.Upper), Status: status}
}

// failed turns a batch call's per-entry failures into one error.
type failed struct {
	Code    string `json:"ErrorCode"`
	Message string `json:"ErrorMessage"`
}

func entryFailure(op string, entries []failed) error {
	for _, e := range entries {
		if e.Code != "" {
			return &apiError{Op: op, Code: e.Code, Message: e.Message, Status: http.StatusOK}
		}
	}
	return nil
}

func (c *client) PutRule(ctx context.Context, bus, name, pattern string) (string, error) {
	var out struct{ RuleArn string }
	err := c.events(ctx, "PutRule", map[string]string{
		"Name": name, "EventBusName": bus, "EventPattern": pattern, "State": "ENABLED",
		"Description": "Temporary: evic is listening on this bus. Safe to delete if evic is no longer running.",
	}, &out)
	return out.RuleArn, err
}

func (c *client) PutTargets(ctx context.Context, bus, rule, id, queueARN string) error {
	var out struct{ FailedEntries []failed }
	err := c.events(ctx, "PutTargets", map[string]any{
		"Rule": rule, "EventBusName": bus, "Targets": []map[string]string{{"Id": id, "Arn": queueARN}},
	}, &out)
	if err != nil {
		return err
	}
	return entryFailure("PutTargets", out.FailedEntries)
}

func (c *client) RemoveTargets(ctx context.Context, bus, rule, id string) error {
	var out struct{ FailedEntries []failed }
	err := c.events(ctx, "RemoveTargets", map[string]any{"Rule": rule, "EventBusName": bus, "Ids": []string{id}}, &out)
	if err != nil {
		return err
	}
	return entryFailure("RemoveTargets", out.FailedEntries)
}

func (c *client) DeleteRule(ctx context.Context, bus, rule string) error {
	return c.events(ctx, "DeleteRule", map[string]string{"Name": rule, "EventBusName": bus}, nil)
}

func (c *client) PutEvent(ctx context.Context, bus, source, detailType, detail string) error {
	var out struct{ Entries []failed }
	err := c.events(ctx, "PutEvents", map[string]any{"Entries": []map[string]string{
		{"EventBusName": bus, "Source": source, "DetailType": detailType, "Detail": detail},
	}}, &out)
	if err != nil {
		return err
	}
	return entryFailure("PutEvents", out.Entries)
}

func (c *client) CreateQueue(ctx context.Context, name string, attributes map[string]string) (string, error) {
	var out struct {
		URL string `json:"QueueUrl"`
	}
	err := c.queues(ctx, "CreateQueue", map[string]any{"QueueName": name, "Attributes": attributes}, &out)
	return out.URL, err
}

func (c *client) QueueARN(ctx context.Context, url string) (string, error) {
	var out struct{ Attributes map[string]string }
	err := c.queues(ctx, "GetQueueAttributes", map[string]any{"QueueUrl": url, "AttributeNames": []string{"QueueArn"}}, &out)
	if err == nil && out.Attributes["QueueArn"] == "" {
		err = errors.New("GetQueueAttributes: the answer has no QueueArn")
	}
	return out.Attributes["QueueArn"], err
}

func (c *client) ReceiveMessages(ctx context.Context, url string, waitSeconds int) ([]queued, error) {
	var out struct{ Messages []queued }
	err := c.queues(ctx, "ReceiveMessage", map[string]any{"QueueUrl": url, "MaxNumberOfMessages": 10, "WaitTimeSeconds": waitSeconds}, &out)
	return out.Messages, err
}

func (c *client) DeleteMessages(ctx context.Context, url string, receipts []string) error {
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
		return &apiError{Op: "DeleteMessageBatch", Code: out.Failed[0].Code, Message: out.Failed[0].Message, Status: http.StatusOK}
	}
	return nil
}

func (c *client) DeleteQueue(ctx context.Context, url string) error {
	return c.queues(ctx, "DeleteQueue", map[string]string{"QueueUrl": url}, nil)
}
