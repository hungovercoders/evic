package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAWS answers the EventBridge and SQS calls the adapter makes, well
// enough to carry an event from PutEvents to ReceiveMessage.
type fakeAWS struct {
	mu       sync.Mutex
	calls    []string
	pattern  string
	messages []string
	gone     bool // the queue has been deleted underneath evic
}

func (f *fakeAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, op, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
	raw, _ := io.ReadAll(r.Body)
	var in struct {
		EventPattern    string
		WaitTimeSeconds int
		Entries         []struct{ Source, DetailType, Detail string }
	}
	_ = json.Unmarshal(raw, &in)
	f.mu.Lock()
	f.calls = append(f.calls, op)
	f.mu.Unlock()
	switch op {
	case "PutRule":
		f.mu.Lock()
		f.pattern = in.EventPattern
		f.mu.Unlock()
		fmt.Fprint(w, `{"RuleArn":"arn:aws:events:eu-west-2:123456789012:rule/payments/evic-test"}`)
	case "CreateQueue":
		fmt.Fprint(w, `{"QueueUrl":"https://sqs.test/123456789012/evic-test"}`)
	case "GetQueueAttributes":
		fmt.Fprint(w, `{"Attributes":{"QueueArn":"arn:aws:sqs:eu-west-2:123456789012:evic-test"}}`)
	case "PutEvents":
		f.mu.Lock()
		for _, e := range in.Entries {
			f.messages = append(f.messages, fmt.Sprintf(`{"version":"0","id":"eb-1","detail-type":%q,"source":%q,"time":"2026-12-07T10:00:00Z","detail":%s}`, e.DetailType, e.Source, e.Detail))
		}
		f.mu.Unlock()
		fmt.Fprint(w, `{"FailedEntryCount":0,"Entries":[{"EventId":"eb-1"}]}`)
	case "ReceiveMessage":
		f.mu.Lock()
		gone := f.gone
		f.mu.Unlock()
		if gone {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"__type":"com.amazonaws.sqs#QueueDoesNotExist","message":"The specified queue does not exist."}`)
			return
		}
		f.receive(w, r, in.WaitTimeSeconds)
	default: // PutTargets, DeleteMessageBatch, RemoveTargets, DeleteRule, DeleteQueue
		fmt.Fprint(w, `{}`)
	}
}

// receive answers at once when there are messages, and otherwise holds
// the request as a long poll does (briefly, for Open's short looks).
func (f *fakeAWS) receive(w http.ResponseWriter, r *http.Request, wait int) {
	deadline := time.After(time.Duration(wait) * 20 * time.Millisecond)
	for {
		f.mu.Lock()
		out := f.messages
		f.messages = nil
		f.mu.Unlock()
		if len(out) > 0 {
			type message struct{ Body, ReceiptHandle string }
			msgs := make([]message, len(out))
			for i, body := range out {
				msgs[i] = message{body, fmt.Sprintf("r%d", i)}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Messages": msgs})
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

func (f *fakeAWS) publish(source, detailType, detail string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, fmt.Sprintf(`{"version":"0","id":"eb-2","detail-type":%q,"source":%q,"time":"2026-12-07T10:00:01Z","detail":%s}`, detailType, source, detail))
}

func (f *fakeAWS) called(op string) int {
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

// onAWS points the adapter at a fake AWS for the length of the test.
func onAWS(t *testing.T) *fakeAWS {
	t.Helper()
	f := &fakeAWS{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	none := filepath.Join(t.TempDir(), "none")
	for name, value := range map[string]string{
		"AWS_ENDPOINT_URL": srv.URL, "AWS_REGION": "eu-west-2", "AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test",
		"AWS_SESSION_TOKEN": "", "AWS_PROFILE": "", "AWS_CA_BUNDLE": "", "AWS_ENDPOINT_URL_SQS": "", "AWS_ENDPOINT_URL_EVENTBRIDGE": "", "AWS_ENDPOINT_URL_SNS": "",
		"AWS_SHARED_CREDENTIALS_FILE": none, "AWS_CONFIG_FILE": none,
	} {
		t.Setenv(name, value)
	}
	return f
}

func TestServeBusCatchesFromTheBusAndCleansUp(t *testing.T) {
	aws := onAWS(t)
	pattern := filepath.Join(t.TempDir(), "pattern.json")
	if err := os.WriteFile(pattern, []byte(`{"source": ["payments-api"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	url, _, stderr, wait := start(t, "serve", "--bus", "payments", "--pattern", pattern, "--contracts", filepath.Join("..", "contracts", "testdata"))
	if code, body := send(t, "GET", url+"/v1/health", ""); code != 200 || !strings.Contains(body, `"adapter":"eventbridge"`) {
		t.Fatalf("health: %d %s", code, body)
	}
	if !strings.HasPrefix(aws.pattern, `{"$or":[{"source":["payments-api"]},{"source":["evic.probe"]`) {
		t.Errorf("the rule's pattern: %s", aws.pattern)
	}
	// There is a bus, so there is nothing to deliver to.
	if code, body := send(t, "POST", url+"/v1/ingest", settled); code != 404 || !strings.Contains(body, `"not-found"`) {
		t.Errorf("ingest with --bus: %d %s", code, body)
	}

	aws.publish("payments-api", "PaymentSettled", `{"paymentId":"p-9","amount":10.5,"currency":"GBP"}`)
	var body string
	eventually(t, "the event from the bus is queryable", func() bool {
		_, body = send(t, "GET", url+"/v1/events?type=PaymentSettled&where=data.paymentId:p-9", "")
		return strings.Contains(body, `"count":1`)
	})
	for _, want := range []string{`"id":"eb-2"`, `"source":"payments-api"`, `"data":{"paymentId":"p-9","amount":10.5,"currency":"GBP"}`, `"valid":true`} {
		if !strings.Contains(body, want) {
			t.Errorf("the event lacks %s: %s", want, body)
		}
	}
	// The probe that proved the rule live is not an event.
	if _, all := send(t, "GET", url+"/v1/events", ""); strings.Contains(all, "probe") {
		t.Errorf("a probe reached the store: %s", all)
	}

	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d, want 0: %s", code, stderr.String())
	}
	for _, op := range []string{"RemoveTargets", "DeleteRule", "DeleteQueue"} {
		if aws.called(op) != 1 {
			t.Errorf("%s was called %d times on the way out, want 1", op, aws.called(op))
		}
	}
	if !strings.Contains(stderr.String(), "(eventbridge adapter)") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestTailBusPrintsJSONLines(t *testing.T) {
	aws := onAWS(t)
	_, stdout, stderr, wait := start(t, "tail", "payments")
	if aws.pattern != `{"source":[{"prefix":""}]}` {
		t.Errorf("with no --pattern the rule should match everything: %s", aws.pattern)
	}
	aws.publish("payments-api", "PaymentSettled", `{"paymentId":"p-9"}`)
	eventually(t, "the event is printed", func() bool { return strings.HasSuffix(stdout.String(), "\n") })
	want := `{"id":"eb-2","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:01Z","data":{"paymentId":"p-9"},"valid":null,"errors":[]}` + "\n"
	if got := stdout.String(); got != want {
		t.Errorf("tail printed\n%s\nwant\n%s", got, want)
	}
	if code := wait(); code != exitOK || aws.called("DeleteQueue") != 1 {
		t.Errorf("stopping: exit %d, DeleteQueue called %d times", code, aws.called("DeleteQueue"))
	}
	if !strings.Contains(stderr.String(), "tailing the bus payments (eventbridge adapter)") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestBusFailuresAndUsage(t *testing.T) {
	onAWS(t)
	dir := t.TempDir()
	notJSON := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(notJSON, []byte(`["not", "an", "object"]`), 0o600)
	for name, args := range map[string][]string{
		"a pattern with no bus":       {"serve", "--pattern", notJSON},
		"a pattern that is not there": {"serve", "--bus", "b", "--pattern", filepath.Join(dir, "none.json")},
		"a pattern that is no object": {"serve", "--bus", "b", "--pattern", notJSON},
		"two buses":                   {"tail", "one", "two"},
		"tail's pattern with no bus":  {"tail", "--pattern", notJSON},
	} {
		if code, _, stderr := run(t, args...); code != exitUsage || !strings.HasPrefix(stderr, "evic: ") {
			t.Errorf("%s: exit %d %q, want 2 and a message", name, code, stderr)
		}
	}

	// No credentials is not a mistake on the command line: evic could
	// not do what was asked.
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	code, _, stderr := run(t, "serve", "--bus", "payments", "--addr", "127.0.0.1:0")
	if code != exitFailure || !strings.Contains(stderr, "no AWS credentials") {
		t.Errorf("no credentials: exit %d %q, want 1", code, stderr)
	}
}

// AWS refusing the rule ends the run with exit 1 and nothing left over.
func TestServeBusThatCannotOpenFails(t *testing.T) {
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"__type":"ResourceNotFoundException","message":"Event bus nope does not exist."}`)
	}))
	defer refuse.Close()
	onAWS(t)
	t.Setenv("AWS_ENDPOINT_URL", refuse.URL)
	code, _, stderr := run(t, "serve", "--bus", "nope", "--addr", "127.0.0.1:0")
	if code != exitFailure || !strings.Contains(stderr, "eventbridge: PutRule: ResourceNotFoundException: Event bus nope does not exist.") {
		t.Errorf("exit %d %q", code, stderr)
	}
}
