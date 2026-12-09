package sns

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/aws"
)

// The adapter is used through the interface everywhere else.
var _ broker.Adapter = (*Adapter)(nil)

const (
	topic        = "arn:aws:sns:eu-west-2:123456789012:orders"
	fakeQueueURL = "https://sqs.eu-west-2.amazonaws.com/123456789012/"
)

// fake stands in for SNS and SQS. It keeps what exists, so a test can
// ask what was left behind.
type fake struct {
	mu    sync.Mutex
	calls []string
	fail  map[string]error // by call name

	queue, subscribed bool
	name              string
	attributes        map[string]string
	endpoint          string
	messages          []aws.Queued
	deleted           int
	lose              int // how many Subscribe answers are lost after SNS has acted
}

func (f *fake) do(call string) error {
	f.calls = append(f.calls, call)
	return f.fail[call]
}

func (f *fake) CreateQueue(_ context.Context, name string, attributes map[string]string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("CreateQueue"); err != nil {
		return "", err
	}
	f.queue, f.name, f.attributes = true, name, attributes
	return fakeQueueURL + name, nil
}

func (f *fake) QueueARN(_ context.Context, url string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("QueueARN"); err != nil {
		return "", err
	}
	return "arn:aws:sqs:eu-west-2:123456789012:" + strings.TrimPrefix(url, fakeQueueURL), nil
}

func (f *fake) Subscribe(_ context.Context, to, queueARN string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("Subscribe"); err != nil {
		return "", err
	}
	f.subscribed, f.endpoint = true, queueARN
	if f.lose > 0 {
		f.lose--
		return "", errors.New("connection reset")
	}
	return to + ":0f1e", nil
}

func (f *fake) Unsubscribe(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("Unsubscribe"); err != nil {
		return err
	}
	if !f.subscribed {
		return &aws.Error{Op: "Unsubscribe", Code: "NotFound"}
	}
	f.subscribed = false
	return nil
}

func (f *fake) publish(body string, attributes map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := aws.Queued{Body: body, Receipt: fmt.Sprintf("r%d", len(f.messages)+f.deleted)}
	for name, value := range attributes {
		if m.Attributes == nil {
			m.Attributes = map[string]struct{ StringValue string }{}
		}
		m.Attributes[name] = struct{ StringValue string }{value}
	}
	f.messages = append(f.messages, m)
}

func (f *fake) ReceiveMessages(ctx context.Context, _ string, _ int) ([]aws.Queued, error) {
	for {
		f.mu.Lock()
		if err := f.do("ReceiveMessages"); err != nil {
			f.mu.Unlock()
			return nil, err
		}
		if !f.queue {
			f.mu.Unlock()
			return nil, &aws.Error{Op: "ReceiveMessage", Code: "QueueDoesNotExist"}
		}
		out := f.messages
		f.messages = nil
		f.mu.Unlock()
		if len(out) > 0 {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

func (f *fake) DeleteMessages(_ context.Context, _ string, receipts []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("DeleteMessages"); err != nil {
		return err
	}
	f.deleted += len(receipts)
	return nil
}

func (f *fake) DeleteQueue(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("DeleteQueue"); err != nil {
		return err
	}
	if !f.queue {
		return &aws.Error{Op: "DeleteQueue", Code: "QueueDoesNotExist"}
	}
	f.queue = false
	return nil
}

// left names what still exists.
func (f *fake) left() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var things []string
	if f.subscribed {
		things = append(things, "subscription")
	}
	if f.queue {
		things = append(things, "queue")
	}
	return strings.Join(things, ",")
}

func (f *fake) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func open(t *testing.T, f *fake, arn string) *Adapter {
	t.Helper()
	a, err := newAdapter(f, Options{Topic: arn})
	if err != nil {
		t.Fatal(err)
	}
	a.pause = time.Millisecond
	if err := a.Open(context.Background()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return a
}

func TestOpenCreatesAnEvicQueueAndSubscribesIt(t *testing.T) {
	f := &fake{}
	a := open(t, f, topic)
	if a.Name() != "sns" {
		t.Errorf("Name: %q", a.Name())
	}
	if !strings.HasPrefix(f.name, Prefix) || len(f.name) != len(Prefix)+8 {
		t.Errorf("the queue is named %q, want evic-<8 hex>", f.name)
	}
	if f.left() != "subscription,queue" || f.endpoint != "arn:aws:sqs:eu-west-2:123456789012:"+f.name {
		t.Errorf("after Open: left %q, subscribed %q", f.left(), f.endpoint)
	}
	for _, want := range []string{
		`"Service":"sns.amazonaws.com"`, `"Action":"sqs:SendMessage"`,
		`"aws:SourceArn":"` + topic + `"`,
		`"Resource":"arn:aws:sqs:eu-west-2:123456789012:` + f.name + `"`,
	} {
		if !strings.Contains(f.attributes["Policy"], want) {
			t.Errorf("the queue policy lacks %s:\n%s", want, f.attributes["Policy"])
		}
	}
	if f.attributes["FifoQueue"] != "" || f.attributes["MessageRetentionPeriod"] != "3600" {
		t.Errorf("the queue's attributes: %v", f.attributes)
	}
}

// A FIFO topic delivers only to a FIFO queue, whose name must say so.
func TestAFIFOTopicGetsAFIFOQueue(t *testing.T) {
	f := &fake{}
	open(t, f, topic+".fifo")
	if !strings.HasSuffix(f.name, ".fifo") || f.attributes["FifoQueue"] != "true" ||
		!strings.Contains(f.attributes["Policy"], `:`+f.name+`"`) {
		t.Errorf("the queue %q has attributes %v", f.name, f.attributes)
	}
}

func TestCheckWantsATopicsARN(t *testing.T) {
	name, region, err := Check(topic)
	if err != nil || name != "orders" || region != "eu-west-2" {
		t.Errorf("Check: %q %q %v", name, region, err)
	}
	for _, bad := range []string{"", "orders", "arn:aws:sqs:eu-west-2:123456789012:orders", "arn:aws:sns:eu-west-2:123456789012:", "arn:aws:sns::123456789012:orders", "arn:aws:sns:eu-west-2:123456789012:orders:sub"} {
		if _, _, err := Check(bad); err == nil {
			t.Errorf("%q was taken for a topic", bad)
		}
		if _, err := newAdapter(&fake{}, Options{Topic: bad}); err == nil {
			t.Errorf("an adapter for %q was made", bad)
		}
	}
}

func TestReceiveReturnsMessagesWithTheirAttributesAndDeletesThem(t *testing.T) {
	f := &fake{}
	a := open(t, f, topic)
	placed := `{"orderId":"o-1"}`
	f.publish(placed, map[string]string{"Ce-Type": "OrderPlaced", "ce-specversion": "1.0"})
	msgs, err := a.Receive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || string(msgs[0].Body) != placed || msgs[0].Received.IsZero() {
		t.Fatalf("Receive returned %+v, want the one message, untouched", msgs)
	}
	got := msgs[0].Attributes
	if got["ce-type"] != "OrderPlaced" || got["ce-specversion"] != "1.0" || got[broker.AttrSubject] != "orders" || len(got) != 3 {
		t.Errorf("the attributes: %v", got)
	}
	if f.deleted != 1 {
		t.Errorf("%d messages deleted, want 1: what Receive takes, it deletes", f.deleted)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := a.Receive(ctx); done <- err }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Receive on a cancelled context returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Receive did not return when its context ended")
	}
}

func TestOpenThatFailsHalfwayLeavesNothingBehind(t *testing.T) {
	for _, call := range []string{"CreateQueue", "QueueARN", "Subscribe"} {
		f := &fake{fail: map[string]error{call: &aws.Error{Op: call, Code: "AuthorizationError", Message: "no"}}}
		a, err := newAdapter(f, Options{Topic: topic})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Open(context.Background()); err == nil || !strings.Contains(err.Error(), "AuthorizationError") {
			t.Errorf("%s failing: Open returned %v", call, err)
		}
		if left := f.left(); left != "" {
			t.Errorf("%s failing: %s left behind", call, left)
		}
	}
}

func TestCloseRemovesEverythingAndIsIdempotent(t *testing.T) {
	f := &fake{}
	a := open(t, f, topic)
	for i := 0; i < 2; i++ {
		if err := a.Close(context.Background()); err != nil {
			t.Errorf("Close %d: %v", i+1, err)
		}
	}
	if f.left() != "" || f.count("Unsubscribe") != 1 || f.count("DeleteQueue") != 1 {
		t.Errorf("left %q after %v", f.left(), f.calls)
	}
	if _, err := a.Receive(context.Background()); err == nil {
		t.Error("Receive worked on a closed adapter")
	}
}

func TestCloseCanBeRetriedAndTreatsGoneAsRemoved(t *testing.T) {
	f := &fake{}
	a := open(t, f, topic)
	f.mu.Lock()
	f.fail = map[string]error{"Unsubscribe": errors.New("connection reset")}
	f.mu.Unlock()
	err := a.Close(context.Background())
	if err == nil || !strings.Contains(err.Error(), "connection reset") || !strings.Contains(err.Error(), "orders") {
		t.Errorf("Close returned %v", err)
	}
	if f.left() != "subscription" {
		t.Errorf("after a failed Unsubscribe the queue should still go: left %q", f.left())
	}
	f.mu.Lock()
	f.fail, f.subscribed = nil, false // someone removed it meanwhile
	f.mu.Unlock()
	if err := a.Close(context.Background()); err != nil {
		t.Errorf("Close again: %v", err)
	}
}

func TestReceiveRetriesOnePollAndEndsOnThree(t *testing.T) {
	f := &fake{}
	a := open(t, f, topic)
	f.mu.Lock()
	f.fail = map[string]error{"ReceiveMessages": errors.New("HTTP 500")}
	f.mu.Unlock()
	if _, err := a.Receive(context.Background()); err == nil || err.Error() != "HTTP 500" {
		t.Errorf("Receive returned %v", err)
	}
	if got := f.count("ReceiveMessages"); got != 3 {
		t.Errorf("Receive polled %d times before giving up, want 3", got)
	}

	// A queue deleted underneath it ends the run at once.
	g := &fake{}
	b := open(t, g, topic)
	g.mu.Lock()
	g.queue = false
	g.mu.Unlock()
	if _, err := b.Receive(context.Background()); !aws.Gone(err) || g.count("ReceiveMessages") != 1 {
		t.Errorf("Receive returned %v after %d polls", err, g.count("ReceiveMessages"))
	}
}

// The client asks SNS for a raw subscription of the queue.
func TestClientSubscribesAndUnsubscribes(t *testing.T) {
	var forms []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		forms = append(forms, r.PostForm)
		if r.PostForm.Get("Action") == "Subscribe" {
			_, _ = io.WriteString(w, `<SubscribeResponse><SubscribeResult><SubscriptionArn>`+topic+`:0f1e</SubscriptionArn></SubscribeResult></SubscribeResponse>`)
			return
		}
		_, _ = io.WriteString(w, `<UnsubscribeResponse><ResponseMetadata><RequestId>r</RequestId></ResponseMetadata></UnsubscribeResponse>`)
	}))
	defer srv.Close()
	c, err := aws.NewClient(aws.Settings{Region: "eu-west-2", AccessKeyID: "k", SecretAccessKey: "s", SNS: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	calls := client{c}
	arn, err := calls.Subscribe(context.Background(), topic, "arn:aws:sqs:eu-west-2:123456789012:evic-1")
	if err != nil || arn != topic+":0f1e" {
		t.Errorf("Subscribe: %q %v", arn, err)
	}
	if err := calls.Unsubscribe(context.Background(), arn); err != nil {
		t.Errorf("Unsubscribe: %v", err)
	}
	if len(forms) != 2 {
		t.Fatalf("%d calls", len(forms))
	}
	sub := forms[0]
	if sub.Get("TopicArn") != topic || sub.Get("Protocol") != "sqs" || sub.Get("Endpoint") != "arn:aws:sqs:eu-west-2:123456789012:evic-1" ||
		sub.Get("ReturnSubscriptionArn") != "true" || sub.Get("Attributes.entry.1.key") != "RawMessageDelivery" || sub.Get("Attributes.entry.1.value") != "true" || sub.Get("Version") != "2010-03-31" {
		t.Errorf("Subscribe sent %v", sub)
	}
	if forms[1].Get("Action") != "Unsubscribe" || forms[1].Get("SubscriptionArn") != arn {
		t.Errorf("Unsubscribe sent %v", forms[1])
	}
}

// A Subscribe whose answer was lost may have worked: the subscription
// is found and removed, not left on the topic pointing at a queue that
// has gone.
func TestALostSubscribeAnswerLeavesNoSubscription(t *testing.T) {
	f := &fake{lose: 1}
	a, err := newAdapter(f, Options{Topic: topic})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Open(context.Background()); err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("Open returned %v", err)
	}
	if left := f.left(); left != "" {
		t.Errorf("%s left behind after %v", left, f.calls)
	}
}

// A message taken is handed on even when it could not be deleted, and
// a queue that cannot be emptied ends the run.
func TestAFailedDeleteStillHandsTheMessagesOn(t *testing.T) {
	f := &fake{}
	a := open(t, f, topic)
	f.mu.Lock()
	f.fail = map[string]error{"DeleteMessages": errors.New("HTTP 500")}
	f.mu.Unlock()
	for i := range 3 {
		f.publish(fmt.Sprintf(`{"n":%d}`, i), nil)
		msgs, err := a.Receive(context.Background())
		if err != nil || len(msgs) != 1 || string(msgs[0].Body) != fmt.Sprintf(`{"n":%d}`, i) {
			t.Fatalf("Receive %d returned %+v, %v", i, msgs, err)
		}
	}
	if _, err := a.Receive(context.Background()); err == nil || err.Error() != "HTTP 500" {
		t.Errorf("after three failed deletes Receive returned %v", err)
	}
}
