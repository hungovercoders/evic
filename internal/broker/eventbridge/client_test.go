package eventbridge

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hungovercoders/evic/internal/broker/aws"
)

// events is a stand-in endpoint that records each call and answers from
// a table keyed by target.
func events(t *testing.T, answers map[string]string) (client, *[]map[string]any) {
	t.Helper()
	var seen []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		target := r.Header.Get("X-Amz-Target")
		seen = append(seen, map[string]any{"target": target, "type": r.Header.Get("Content-Type"), "body": body})
		_, _ = io.WriteString(w, answers[target])
	}))
	t.Cleanup(srv.Close)
	c, err := aws.NewClient(aws.Settings{Region: "eu-west-2", AccessKeyID: "k", SecretAccessKey: "s", Events: srv.URL, SQS: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client{c}, &seen
}

func TestClientSpeaksEventBridge(t *testing.T) {
	c, seen := events(t, map[string]string{
		"AWSEvents.PutRule":       `{"RuleArn":"arn:aws:events:eu-west-2:1:rule/b/evic-1"}`,
		"AWSEvents.PutTargets":    `{"FailedEntryCount":0,"FailedEntries":[]}`,
		"AWSEvents.PutEvents":     `{"FailedEntryCount":0,"Entries":[{"EventId":"e"}]}`,
		"AWSEvents.RemoveTargets": `{"FailedEntryCount":0,"FailedEntries":[]}`,
		"AWSEvents.DeleteRule":    `{}`,
	})
	ctx := context.Background()
	if arn, err := c.PutRule(ctx, "b", "evic-1", everything); err != nil || arn != "arn:aws:events:eu-west-2:1:rule/b/evic-1" {
		t.Errorf("PutRule: %q %v", arn, err)
	}
	if err := c.PutTargets(ctx, "b", "evic-1", "evic", "arn:q"); err != nil {
		t.Errorf("PutTargets: %v", err)
	}
	if err := c.PutEvent(ctx, "b", "s", "T", "{}"); err != nil {
		t.Errorf("PutEvent: %v", err)
	}
	if err := c.RemoveTargets(ctx, "b", "evic-1", "evic"); err != nil {
		t.Errorf("RemoveTargets: %v", err)
	}
	if err := c.DeleteRule(ctx, "b", "evic-1"); err != nil {
		t.Errorf("DeleteRule: %v", err)
	}
	for _, call := range *seen {
		if call["type"] != "application/x-amz-json-1.1" {
			t.Errorf("%s: content type %v", call["target"], call["type"])
		}
	}
	rule := (*seen)[0]["body"].(map[string]any)
	if rule["Name"] != "evic-1" || rule["EventBusName"] != "b" || rule["State"] != "ENABLED" || rule["EventPattern"] != everything {
		t.Errorf("PutRule sent %v", rule)
	}
}

func TestClientReadsFailedEntries(t *testing.T) {
	c, _ := events(t, map[string]string{
		"AWSEvents.PutTargets": `{"FailedEntryCount":1,"FailedEntries":[{"TargetId":"evic","ErrorCode":"ConcurrentModificationException","ErrorMessage":"busy"}]}`,
		"AWSEvents.PutEvents":  `{"FailedEntryCount":1,"Entries":[{"ErrorCode":"InternalFailure","ErrorMessage":"oops"}]}`,
	})
	ctx := context.Background()
	for name, err := range map[string]error{
		"PutTargets": c.PutTargets(ctx, "b", "r", "evic", "arn"),
		"PutEvent":   c.PutEvent(ctx, "b", "s", "T", "{}"),
	} {
		if !aws.Refused(err) || aws.Gone(err) {
			t.Errorf("%s: a failed entry returned %v", name, err)
		}
	}
}
