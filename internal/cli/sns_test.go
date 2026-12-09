package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const ordersTopic = "arn:aws:sns:eu-west-2:123456789012:orders"

// fakeSNS answers the SNS and SQS calls the adapter makes: the query
// protocol for the one, JSON for the other. What is published to it
// lands in the queue as SNS delivers a raw message.
type fakeSNS struct {
	mu       sync.Mutex
	calls    []string
	form     map[string]string // what Subscribe was sent
	messages []map[string]any
}

func (f *fakeSNS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, op, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
	if op == "" {
		_ = r.ParseForm()
		op = r.PostForm.Get("Action")
	}
	f.mu.Lock()
	f.calls = append(f.calls, op)
	f.mu.Unlock()
	switch op {
	case "Subscribe":
		f.mu.Lock()
		f.form = map[string]string{}
		for name := range r.PostForm {
			f.form[name] = r.PostForm.Get(name)
		}
		f.mu.Unlock()
		if !strings.HasSuffix(r.PostForm.Get("TopicArn"), ":orders") {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `<ErrorResponse><Error><Type>Sender</Type><Code>NotFound</Code><Message>Topic does not exist</Message></Error></ErrorResponse>`)
			return
		}
		fmt.Fprint(w, `<SubscribeResponse><SubscribeResult><SubscriptionArn>`+ordersTopic+`:0f1e</SubscriptionArn></SubscribeResult></SubscribeResponse>`)
	case "Unsubscribe":
		fmt.Fprint(w, `<UnsubscribeResponse/>`)
	case "CreateQueue":
		fmt.Fprint(w, `{"QueueUrl":"https://sqs.test/123456789012/evic-test"}`)
	case "GetQueueAttributes":
		fmt.Fprint(w, `{"Attributes":{"QueueArn":"arn:aws:sqs:eu-west-2:123456789012:evic-test"}}`)
	case "ReceiveMessage":
		f.receive(w, r)
	default: // DeleteMessageBatch, DeleteQueue
		_, _ = io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, `{}`)
	}
}

// receive answers at once when there are messages, and otherwise holds
// the request briefly, as a long poll does.
func (f *fakeSNS) receive(w http.ResponseWriter, r *http.Request) {
	deadline := time.After(200 * time.Millisecond)
	for {
		f.mu.Lock()
		out := f.messages
		f.messages = nil
		f.mu.Unlock()
		if len(out) > 0 {
			_ = json.NewEncoder(w).Encode(map[string]any{"Messages": out})
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline:
			fmt.Fprint(w, `{}`)
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func (f *fakeSNS) publish(body string, attributes map[string]string) {
	held := map[string]any{}
	for name, value := range attributes {
		held[name] = map[string]string{"DataType": "String", "StringValue": value}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, map[string]any{"Body": body, "ReceiptHandle": fmt.Sprintf("r%d", len(f.calls)), "MessageAttributes": held})
}

func (f *fakeSNS) called(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == op {
			n++
		}
	}
	return n
}

// onSNS points the adapter at a fake AWS for the length of the test.
func onSNS(t *testing.T) *fakeSNS {
	t.Helper()
	onAWS(t)
	f := &fakeSNS{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
	return f
}

func TestServeSNSCatchesFromTheTopicAndCleansUp(t *testing.T) {
	aws := onSNS(t)
	url, _, stderr, wait := start(t, "serve", "--sns", ordersTopic)
	if code, body := send(t, "GET", url+"/v1/health", ""); code != 200 || !strings.Contains(body, `"adapter":"sns"`) {
		t.Fatalf("health: %d %s", code, body)
	}
	aws.mu.Lock()
	form := aws.form
	aws.mu.Unlock()
	if form["TopicArn"] != ordersTopic || form["Protocol"] != "sqs" || form["Endpoint"] != "arn:aws:sqs:eu-west-2:123456789012:evic-test" || form["Attributes.entry.1.key"] != "RawMessageDelivery" {
		t.Errorf("Subscribe was sent %v", form)
	}
	// There is a topic, so there is nothing to deliver to.
	if code, body := send(t, "POST", url+"/v1/ingest", settled); code != 404 || !strings.Contains(body, `"not-found"`) {
		t.Errorf("ingest with --sns: %d %s", code, body)
	}

	// A CloudEvent in binary mode, its attributes the message's own; an
	// EventBridge event forwarded to the topic; and a message with no
	// envelope, which is known by the topic.
	aws.publish(`{"orderId":"o-1"}`, map[string]string{"ce-specversion": "1.0", "ce-type": "OrderPlaced", "ce-source": "orders-api", "ce-id": "ce-1"})
	aws.publish(`{"version":"0","id":"eb-1","detail-type":"OrderShipped","source":"warehouse","time":"2026-12-07T10:00:00Z","detail":{"orderId":"o-1"}}`, nil)
	aws.publish(`{"orderId":"o-2"}`, nil)
	var body string
	eventually(t, "the messages on the topic are queryable", func() bool {
		_, body = send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"count":3`)
	})
	for _, want := range []string{
		`"id":"ce-1","type":"OrderPlaced","source":"orders-api"`,
		`"id":"eb-1","type":"OrderShipped","source":"warehouse","time":"2026-12-07T10:00:00Z","data":{"orderId":"o-1"}`,
		`"type":"orders"`, `"data":{"orderId":"o-2"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the events lack %s: %s", want, body)
		}
	}

	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d, want 0: %s", code, stderr.String())
	}
	for _, op := range []string{"Unsubscribe", "DeleteQueue"} {
		if aws.called(op) != 1 {
			t.Errorf("%s was called %d times on the way out, want 1", op, aws.called(op))
		}
	}
	if !strings.Contains(stderr.String(), "(sns adapter)") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestTailSNSPrintsJSONLines(t *testing.T) {
	aws := onSNS(t)
	_, stdout, stderr, wait := start(t, "tail", "--sns", ordersTopic)
	aws.publish(`{"version":"0","id":"eb-1","detail-type":"OrderShipped","source":"warehouse","time":"2026-12-07T10:00:00Z","detail":{"orderId":"o-1"}}`, nil)
	eventually(t, "the event is printed", func() bool { return strings.HasSuffix(stdout.String(), "\n") })
	want := `{"id":"eb-1","type":"OrderShipped","source":"warehouse","time":"2026-12-07T10:00:00Z","data":{"orderId":"o-1"},"valid":null,"errors":[]}` + "\n"
	if got := stdout.String(); got != want {
		t.Errorf("tail printed\n%s\nwant\n%s", got, want)
	}
	if code := wait(); code != exitOK || aws.called("DeleteQueue") != 1 {
		t.Errorf("stopping: exit %d, DeleteQueue called %d times", code, aws.called("DeleteQueue"))
	}
	if !strings.Contains(stderr.String(), "tailing the topic "+ordersTopic+" (sns adapter)") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestSNSUsageAndRefusals(t *testing.T) {
	aws := onSNS(t)
	for name, args := range map[string][]string{
		"a name, not an ARN": {"serve", "--sns", "orders"},
		"with a bus":         {"serve", "--sns", ordersTopic, "--bus", "payments"},
		"with --nats":        {"serve", "--sns", ordersTopic, "--nats", "nats://localhost:4222"},
		"with --topic":       {"serve", "--sns", ordersTopic, "--topic", "orders"},
		"with tail's bus":    {"tail", "payments", "--sns", ordersTopic},
	} {
		if code, _, stderr := run(t, args...); code != exitUsage || !strings.Contains(stderr, string(CodeSNS)) {
			t.Errorf("%s: exit %d: %s", name, code, stderr)
		}
	}
	if code, _, stderr := run(t, "serve", "--sns", ordersTopic, "--pattern", "p.json"); code != exitUsage || !strings.Contains(stderr, string(CodePattern)) {
		t.Errorf("--pattern with --sns: exit %d: %s", code, stderr)
	}
	if code, _, stderr := run(t, "serve", "--sns", ordersTopic, "--reconnect", "30s"); code != exitUsage || !strings.Contains(stderr, string(CodeFlag)) {
		t.Errorf("--reconnect with --sns: exit %d: %s", code, stderr)
	}
	if aws.called("CreateQueue") != 0 {
		t.Error("a queue was created for a command that could not run")
	}

	// A topic in another region than evic is set to.
	if code, _, stderr := run(t, "serve", "--sns", "arn:aws:sns:us-east-1:123456789012:orders"); code != exitFailure || !strings.Contains(stderr, string(CodeAWS)) || !strings.Contains(stderr, "us-east-1") {
		t.Errorf("another region: exit %d: %s", code, stderr)
	}
	// A topic that is not there: the queue made for it is removed.
	code, _, stderr := run(t, "serve", "--sns", "arn:aws:sns:eu-west-2:123456789012:nope", "--addr", "127.0.0.1:0")
	if code != exitFailure || !strings.Contains(stderr, string(CodeOpen)) || !strings.Contains(stderr, "Topic does not exist") {
		t.Errorf("a missing topic: exit %d: %s", code, stderr)
	}
	if aws.called("CreateQueue") != 1 || aws.called("DeleteQueue") != 1 || aws.called("Unsubscribe") != 0 {
		t.Errorf("a missing topic left: %v", aws.calls)
	}
}
