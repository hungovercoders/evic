package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/hungovercoders/evic/internal/broker/aws"
)

// snsVersion is the SNS API's.
const snsVersion = "2010-03-31"

// onTopics proves evic serve --sns on a standard topic and a FIFO one.
func onTopics(evic string, env []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	settings, err := aws.Resolve(func(name string) string {
		for _, pair := range env {
			if value, ok := strings.CutPrefix(pair, name+"="); ok {
				return value
			}
		}
		return ""
	})
	if err != nil {
		return err
	}
	client, err := aws.NewClient(settings)
	if err != nil {
		return err
	}
	for _, topic := range []string{"orders", "orders.fifo"} {
		if err := onTopic(ctx, client, evic, env, topic); err != nil {
			return err
		}
	}
	return nil
}

// onTopic proves evic serve --sns against the emulator: it makes a
// topic, has evic listen on it, publishes a CloudEvent in each mode and a
// message with no envelope, asks evic for them, and then checks that
// stopping evic removed its subscription and its queue. A topic whose
// name ends .fifo is made a FIFO topic, which delivers only to a FIFO
// queue.
func onTopic(ctx context.Context, client *aws.Client, evic string, env []string, name string) error {
	fifo := strings.HasSuffix(name, ".fifo")
	settings := client.Settings
	sns := func(op string, params map[string]string, out any) error {
		return client.Query(ctx, settings.SNS, "sns", snsVersion, op, params, out)
	}
	var made struct {
		ARN string `xml:"CreateTopicResult>TopicArn"`
	}
	topic := map[string]string{"Name": name}
	if fifo {
		topic["Attributes.entry.1.key"], topic["Attributes.entry.1.value"] = "FifoTopic", "true"
		topic["Attributes.entry.2.key"], topic["Attributes.entry.2.value"] = "ContentBasedDeduplication", "true"
	}
	if err := sns("CreateTopic", topic, &made); err != nil {
		return err
	}
	defer func() { _ = sns("DeleteTopic", map[string]string{"TopicArn": made.ARN}, nil) }()

	out := &log{}
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the binary this script has just built
	serve := exec.Command(evic, "serve", "--json", "--sns", made.ARN, "--addr", "127.0.0.1:0") //nolint:gosec // the binary this script has just built
	serve.Env, serve.Stderr = env, out
	fmt.Println("$ evic serve --sns", made.ARN)
	if err := serve.Start(); err != nil {
		return err
	}
	defer func() { _ = serve.Process.Kill() }() // a no-op once it has exited
	logs := func(err error) error { return fmt.Errorf("sns: %w\nevic: %s", err, out) }
	url, err := listening(out)
	if err != nil {
		return logs(err)
	}

	if err := publish(sns, made.ARN, fifo); err != nil {
		return logs(err)
	}
	if err := heard(ctx, url, map[string]string{
		"OrderPlaced":  `"source":"orders-api"`,
		"OrderShipped": `"data":{"orderId":"o-2"}`,
		name:           `"data":{"orderId":"o-3"}`,
	}); err != nil {
		return logs(err)
	}

	if err := interrupt(serve); err != nil {
		return logs(err)
	}
	var left struct {
		Subscriptions []string `xml:"ListSubscriptionsByTopicResult>Subscriptions>member>SubscriptionArn"`
	}
	if err := sns("ListSubscriptionsByTopic", map[string]string{"TopicArn": made.ARN}, &left); err != nil {
		return logs(err)
	}
	var queues struct {
		URLs []string `json:"QueueUrls"`
	}
	if err := client.JSON(ctx, settings.SQS, "sqs", "application/x-amz-json-1.0", "AmazonSQS.ListQueues", "ListQueues", map[string]string{"QueueNamePrefix": "evic-"}, &queues); err != nil {
		return logs(err)
	}
	if len(left.Subscriptions) > 0 || len(queues.URLs) > 0 {
		return logs(fmt.Errorf("evic left behind the subscriptions %v and the queues %v", left.Subscriptions, queues.URLs))
	}
	fmt.Println("integration: the three messages on", name, "were heard, and nothing was left behind")
	return nil
}

// heard polls evic until it holds one event of each type, each holding
// the text given for it.
func heard(ctx context.Context, url string, want map[string]string) error {
	var missing []string
	for {
		missing = missing[:0]
		for kind, text := range want {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/v1/events?type="+kind, nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return err
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			var body struct{ Count int }
			if json.Unmarshal(raw, &body) != nil || body.Count != 1 || !strings.Contains(string(raw), text) {
				missing = append(missing, fmt.Sprintf("%s (%s)", kind, strings.TrimSpace(string(raw))))
			}
		}
		if len(missing) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("evic did not hear " + strings.Join(missing, "; "))
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// publish puts three messages on the topic: a structured CloudEvent, a
// binary-mode one whose attributes are the message's own, and a message
// with no envelope.
func publish(sns func(op string, params map[string]string, out any) error, topic string, fifo bool) error {
	for _, message := range []map[string]string{
		{"Message": `{"specversion":"1.0","id":"ce-1","type":"OrderPlaced","source":"orders-api","data":{"orderId":"o-1"}}`},
		{
			"Message":                                     `{"orderId":"o-2"}`,
			"MessageAttributes.entry.1.Name":              "ce-specversion",
			"MessageAttributes.entry.1.Value.DataType":    "String",
			"MessageAttributes.entry.1.Value.StringValue": "1.0",
			"MessageAttributes.entry.2.Name":              "ce-type",
			"MessageAttributes.entry.2.Value.DataType":    "String",
			"MessageAttributes.entry.2.Value.StringValue": "OrderShipped",
			"MessageAttributes.entry.3.Name":              "ce-source",
			"MessageAttributes.entry.3.Value.DataType":    "String",
			"MessageAttributes.entry.3.Value.StringValue": "warehouse",
		},
		{"Message": `{"orderId":"o-3"}`},
	} {
		message["TopicArn"] = topic
		if fifo {
			message["MessageGroupId"] = "orders"
		}
		if err := sns("Publish", message, nil); err != nil {
			return err
		}
	}
	return nil
}
