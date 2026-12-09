package eventbridge

import (
	"context"
	"net/http"

	"github.com/hungovercoders/evic/internal/broker/aws"
)

// api is the handful of EventBridge and SQS calls the adapter makes. The
// adapter is written against it so its tests can stand a fake in AWS's
// place.
type api interface {
	aws.Queue
	PutRule(ctx context.Context, bus, name, pattern string) (arn string, err error)
	PutTargets(ctx context.Context, bus, rule, id, queueARN string) error
	RemoveTargets(ctx context.Context, bus, rule, id string) error
	DeleteRule(ctx context.Context, bus, rule string) error
	PutEvent(ctx context.Context, bus, source, detailType, detail string) error
}

// client adds the EventBridge calls to the shared client's SQS ones.
type client struct{ *aws.Client }

// EventBridge is AWS JSON 1.1 under the target prefix AWSEvents and signs
// as "events".
func (c client) events(ctx context.Context, op string, in, out any) error {
	return c.JSON(ctx, c.Settings.Events, "events", "application/x-amz-json-1.1", "AWSEvents."+op, op, in, out)
}

// failed turns a batch call's per-entry failures into one error.
type failed struct {
	Code    string `json:"ErrorCode"`
	Message string `json:"ErrorMessage"`
}

func entryFailure(op string, entries []failed) error {
	for _, e := range entries {
		if e.Code != "" {
			return &aws.Error{Op: op, Code: e.Code, Message: e.Message, Status: http.StatusOK}
		}
	}
	return nil
}

func (c client) PutRule(ctx context.Context, bus, name, pattern string) (string, error) {
	var out struct{ RuleArn string }
	err := c.events(ctx, "PutRule", map[string]string{
		"Name": name, "EventBusName": bus, "EventPattern": pattern, "State": "ENABLED",
		"Description": "Temporary: evic is listening on this bus. Safe to delete if evic is no longer running.",
	}, &out)
	return out.RuleArn, err
}

func (c client) PutTargets(ctx context.Context, bus, rule, id, queueARN string) error {
	var out struct{ FailedEntries []failed }
	err := c.events(ctx, "PutTargets", map[string]any{
		"Rule": rule, "EventBusName": bus, "Targets": []map[string]string{{"Id": id, "Arn": queueARN}},
	}, &out)
	if err != nil {
		return err
	}
	return entryFailure("PutTargets", out.FailedEntries)
}

func (c client) RemoveTargets(ctx context.Context, bus, rule, id string) error {
	var out struct{ FailedEntries []failed }
	err := c.events(ctx, "RemoveTargets", map[string]any{"Rule": rule, "EventBusName": bus, "Ids": []string{id}}, &out)
	if err != nil {
		return err
	}
	return entryFailure("RemoveTargets", out.FailedEntries)
}

func (c client) DeleteRule(ctx context.Context, bus, rule string) error {
	return c.events(ctx, "DeleteRule", map[string]string{"Name": rule, "EventBusName": bus}, nil)
}

func (c client) PutEvent(ctx context.Context, bus, source, detailType, detail string) error {
	var out struct{ Entries []failed }
	err := c.events(ctx, "PutEvents", map[string]any{"Entries": []map[string]string{
		{"EventBusName": bus, "Source": source, "DetailType": detailType, "Detail": detail},
	}}, &out)
	if err != nil {
		return err
	}
	return entryFailure("PutEvents", out.Entries)
}
