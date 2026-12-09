package eventbridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/aws"
)

// The adapter is used through the interface everywhere else.
var _ broker.Adapter = (*Adapter)(nil)

// fake stands in for EventBridge and SQS. It keeps what exists, so a
// test can ask what was left behind, and delivers an event published to
// the bus into the queue once the rule has a target, after `lag` further
// publishes: the delay real EventBridge has.
type fake struct {
	mu    sync.Mutex
	calls []string
	fail  map[string]error // by call name
	lag   int

	rule, target, queue bool
	pattern             string
	policy              string
	messages            []aws.Queued
	deleted             int
	receipt             int
}

const (
	fakeRuleARN  = "arn:aws:events:eu-west-2:123456789012:rule/payments/"
	fakeQueueURL = "https://sqs.eu-west-2.amazonaws.com/123456789012/"
)

func (f *fake) do(call string) error {
	f.calls = append(f.calls, call)
	return f.fail[call]
}

func (f *fake) PutRule(_ context.Context, _, name, pattern string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("PutRule"); err != nil {
		return "", err
	}
	f.rule, f.pattern = true, pattern
	return fakeRuleARN + name, nil
}

func (f *fake) CreateQueue(_ context.Context, name string, attributes map[string]string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("CreateQueue"); err != nil {
		return "", err
	}
	f.queue, f.policy = true, attributes["Policy"]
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

func (f *fake) PutTargets(context.Context, string, string, string, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("PutTargets"); err != nil {
		return err
	}
	f.target = true
	return nil
}

func (f *fake) PutEvent(_ context.Context, _, source, detailType, detail string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("PutEvent"); err != nil {
		return err
	}
	if f.lag > 0 {
		f.lag--
		return nil
	}
	if f.rule && f.target && f.queue {
		f.deliver(fmt.Sprintf(`{"version":"0","id":"x","source":%q,"detail-type":%q,"detail":%s}`, source, detailType, detail))
	}
	return nil
}

// deliver puts a message on the queue; the caller holds the lock.
func (f *fake) deliver(body string) {
	f.receipt++
	f.messages = append(f.messages, aws.Queued{Body: body, Receipt: fmt.Sprintf("r%d", f.receipt)})
}

func (f *fake) publish(body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deliver(body)
}

func (f *fake) ReceiveMessages(ctx context.Context, _ string, wait int) ([]aws.Queued, error) {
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
		// Open's short looks come back empty at once; Receive's long
		// poll waits for a message or the caller giving up.
		if len(out) > 0 || wait < aws.MaxWait {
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

func (f *fake) RemoveTargets(context.Context, string, string, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("RemoveTargets"); err != nil {
		return err
	}
	if !f.target {
		return &aws.Error{Op: "RemoveTargets", Code: "ResourceNotFoundException"}
	}
	f.target = false
	return nil
}

func (f *fake) DeleteRule(context.Context, string, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.do("DeleteRule"); err != nil {
		return err
	}
	if f.target {
		return &aws.Error{Op: "DeleteRule", Code: "ValidationException", Message: "Rule can't be deleted since it has targets."}
	}
	f.rule = false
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
	for name, there := range map[string]bool{"rule": f.rule, "target": f.target, "queue": f.queue} {
		if there {
			things = append(things, name)
		}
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

func open(t *testing.T, f *fake, opts Options) *Adapter {
	t.Helper()
	if opts.Bus == "" {
		opts.Bus = "payments"
	}
	a, err := newAdapter(f, opts)
	if err != nil {
		t.Fatal(err)
	}
	a.openTimeout = 2 * time.Second
	if err := a.Open(context.Background()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return a
}

func TestOpenCreatesAnEvicRuleAndQueueAndWaitsForAProbe(t *testing.T) {
	f := &fake{lag: 3}
	a := open(t, f, Options{})
	if a.Name() != "eventbridge" {
		t.Errorf("Name: %q", a.Name())
	}
	if !strings.HasPrefix(a.name, Prefix) || len(a.name) != len(Prefix)+8 {
		t.Errorf("the resources are named %q, want evic-<8 hex>", a.name)
	}
	if f.left() == "" || f.pattern != everything {
		t.Errorf("after Open: left %q, pattern %s", f.left(), f.pattern)
	}
	// Three probes vanished before the rule was live; Open kept asking.
	if got := f.count("PutEvent"); got != 4 {
		t.Errorf("Open published %d probes, want 4: it returns on the first one to arrive", got)
	}
	for _, want := range []string{
		`"Service":"events.amazonaws.com"`, `"Action":"sqs:SendMessage"`,
		`"aws:SourceArn":"` + fakeRuleARN + a.name + `"`,
		`"Resource":"arn:aws:sqs:eu-west-2:123456789012:` + a.name + `"`,
	} {
		if !strings.Contains(f.policy, want) {
			t.Errorf("the queue policy lacks %s:\n%s", want, f.policy)
		}
	}
	if f.deleted != 1 {
		t.Errorf("the probe was not deleted from the queue: %d deletions", f.deleted)
	}
}

func TestAPatternStillLetsTheProbeThrough(t *testing.T) {
	f := &fake{}
	a := open(t, f, Options{Pattern: []byte("{\n  \"source\": [\"payments-api\"]\n}\n")})
	want := `{"$or":[{"source":["payments-api"]},{"source":["evic.probe"],"detail":{"probe":["` + a.token + `"]}}]}`
	if f.pattern != want {
		t.Errorf("the rule's pattern is\n%s\nwant\n%s", f.pattern, want)
	}
	for _, bad := range []string{"[]", `"x"`, "{"} {
		if _, err := newAdapter(f, Options{Bus: "b", Pattern: []byte(bad)}); err == nil {
			t.Errorf("the pattern %s was accepted", bad)
		}
	}
	if _, err := newAdapter(f, Options{}); err == nil {
		t.Error("an adapter with no bus was accepted")
	}
}

func TestReceiveReturnsEventsDeletesThemAndDropsProbes(t *testing.T) {
	f := &fake{}
	a := open(t, f, Options{})
	settled := `{"source":"payments-api","detail-type":"PaymentSettled","detail":{"paymentId":"p-1"}}`
	f.publish(fmt.Sprintf(`{"source":"evic.probe","detail-type":"evic probe","detail":{"probe":%q}}`, a.token)) // a late probe
	f.publish(settled)
	msgs, err := a.Receive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || string(msgs[0].Body) != settled || msgs[0].Received.IsZero() {
		t.Fatalf("Receive returned %+v, want the one event, untouched", msgs)
	}
	if f.deleted != 3 { // Open's probe, the late probe and the event
		t.Errorf("%d messages deleted, want 3: what Receive takes, it deletes", f.deleted)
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

// An event that arrives while Open is still waiting for its probe was
// caught, and must not be lost with the probe.
func TestAnEventCaughtDuringOpenIsKept(t *testing.T) {
	f := &fake{lag: 1}
	a, _ := newAdapter(f, Options{Bus: "payments"})
	f.publish(`{"detail-type":"Early","detail":{}}`)
	if err := a.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs, err := a.Receive(context.Background())
	if err != nil || len(msgs) != 1 || !strings.Contains(string(msgs[0].Body), "Early") {
		t.Errorf("Receive after Open: %+v %v", msgs, err)
	}
}

func TestOpenThatFailsHalfwayLeavesNothingBehind(t *testing.T) {
	refused := &aws.Error{Op: "x", Code: "AccessDeniedException", Message: "no"}
	dropped := errors.New("connection reset")
	for _, step := range []string{"PutRule", "CreateQueue", "QueueARN", "PutTargets", "PutEvent", "ReceiveMessages", "DeleteMessages"} {
		for kind, failure := range map[string]error{"refused": refused, "dropped": dropped} {
			f := &fake{fail: map[string]error{step: failure}}
			a, _ := newAdapter(f, Options{Bus: "payments"})
			err := a.Open(context.Background())
			if !errors.Is(err, failure) {
				t.Errorf("%s %s: Open returned %v", step, kind, err)
			}
			if left := f.left(); left != "" {
				t.Errorf("%s %s: Open left %s behind", step, kind, left)
			}
			if err := a.Close(context.Background()); err != nil {
				t.Errorf("%s %s: Close after a failed Open: %v", step, kind, err)
			}
		}
	}
}

func TestOpenGivesUpAndCleansUpWhenNoProbeArrives(t *testing.T) {
	f := &fake{lag: 1 << 30}
	a, _ := newAdapter(f, Options{Bus: "payments"})
	a.openTimeout = 20 * time.Millisecond
	err := a.Open(context.Background())
	if err == nil || !strings.Contains(err.Error(), "delivered nothing") {
		t.Errorf("Open returned %v", err)
	}
	if left := f.left(); left != "" {
		t.Errorf("Open left %s behind", left)
	}
}

func TestOpenInterruptedCleansUpOnAContextOfItsOwn(t *testing.T) {
	f := &fake{lag: 1 << 30}
	a, _ := newAdapter(f, Options{Bus: "payments"})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for f.count("PutEvent") < 3 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	if err := a.Open(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Open returned %v", err)
	}
	if left := f.left(); left != "" {
		t.Errorf("an interrupted Open left %s behind", left)
	}
}

func TestCloseRemovesEverythingAndIsIdempotent(t *testing.T) {
	f := &fake{}
	a := open(t, f, Options{})
	if err := a.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if left := f.left(); left != "" {
		t.Errorf("Close left %s behind", left)
	}
	before := len(f.calls)
	if err := a.Close(context.Background()); err != nil {
		t.Errorf("a second Close: %v", err)
	}
	if len(f.calls) != before {
		t.Errorf("a second Close called AWS again: %v", f.calls[before:])
	}
	if _, err := a.Receive(context.Background()); err == nil {
		t.Error("Receive after Close returned no error")
	}
	if len(f.calls) != before {
		t.Errorf("Receive after Close called AWS: %v", f.calls[before:])
	}
	// Close before Open has nothing to do.
	b, _ := newAdapter(&fake{}, Options{Bus: "payments"})
	if err := b.Close(context.Background()); err != nil {
		t.Errorf("Close before Open: %v", err)
	}
}

// A Close that fails partway says what is left, and a second Close
// finishes the job without repeating what worked.
func TestCloseCanBeRetriedAfterAFailure(t *testing.T) {
	f := &fake{}
	a := open(t, f, Options{})
	f.fail = map[string]error{"DeleteRule": errors.New("throttled")}
	err := a.Close(context.Background())
	if err == nil || !strings.Contains(err.Error(), a.name) {
		t.Fatalf("Close returned %v, want an error naming %s", err, a.name)
	}
	if left := f.left(); left != "rule" {
		t.Errorf("after the failed Close %q is left, want only the rule: the queue goes whatever happens to the rule", left)
	}
	f.fail = nil
	if err := a.Close(context.Background()); err != nil || f.left() != "" {
		t.Errorf("the second Close: %v, left %q", err, f.left())
	}
	if got := f.count("DeleteQueue"); got != 1 {
		t.Errorf("DeleteQueue was called %d times, want 1", got)
	}
}

// Something else removed the resources first: to Close that is done.
func TestCloseTreatsAlreadyGoneAsRemoved(t *testing.T) {
	f := &fake{}
	a := open(t, f, Options{})
	f.mu.Lock()
	f.rule, f.target, f.queue = false, false, false
	f.mu.Unlock()
	if err := a.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestReceiveRetriesOnePollAndEndsOnThree(t *testing.T) {
	f := &fake{}
	a := open(t, f, Options{})
	f.mu.Lock()
	f.fail = map[string]error{"ReceiveMessages": errors.New("HTTP 500")}
	f.mu.Unlock()
	start := f.count("ReceiveMessages")
	if _, err := a.Receive(context.Background()); err == nil || err.Error() != "HTTP 500" {
		t.Errorf("Receive returned %v", err)
	}
	if got := f.count("ReceiveMessages") - start; got != 3 {
		t.Errorf("Receive polled %d times before giving up, want 3", got)
	}
}

// An event taken is handed on even when it could not be deleted, and a
// queue that cannot be emptied ends the run.
func TestAFailedDeleteStillHandsTheEventsOn(t *testing.T) {
	f := &fake{}
	a := open(t, f, Options{})
	f.mu.Lock()
	f.fail = map[string]error{"DeleteMessages": errors.New("HTTP 500")}
	f.mu.Unlock()
	for i := range 3 {
		f.publish(fmt.Sprintf(`{"n":%d}`, i))
		msgs, err := a.Receive(context.Background())
		if err != nil || len(msgs) != 1 || string(msgs[0].Body) != fmt.Sprintf(`{"n":%d}`, i) {
			t.Fatalf("Receive %d returned %+v, %v", i, msgs, err)
		}
	}
	if _, err := a.Receive(context.Background()); err == nil || err.Error() != "HTTP 500" {
		t.Errorf("after three failed deletes Receive returned %v", err)
	}
}
