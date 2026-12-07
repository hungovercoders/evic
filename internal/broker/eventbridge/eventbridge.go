// Package eventbridge is the adapter for an Amazon EventBridge bus. A
// bus cannot be read from, only subscribed to, so Open puts a temporary
// rule on the bus with a temporary SQS queue as its target, Receive
// long-polls the queue and Close removes both. Everything it creates is
// named evic-<random>, so a leftover is easy to find.
//
// It talks to AWS over signed HTTPS with the standard library: there is
// no SDK in evic. An emulator is reached the way the AWS CLI reaches
// one, through AWS_ENDPOINT_URL (and AWS_CA_BUNDLE if it serves HTTPS).
package eventbridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

// Prefix starts the name of everything the adapter creates.
const Prefix = "evic-"

// everything is the pattern used when none is given. EventBridge has no
// empty pattern; every event has a source, and every string starts with
// the empty prefix.
const everything = `{"source":[{"prefix":""}]}`

const (
	targetID    = "evic"
	probeSource = "evic.probe"
	probeType   = "evic probe"
)

// Options say what to listen to.
type Options struct {
	// Bus is the event bus's name or ARN.
	Bus string
	// Pattern is an EventBridge event pattern; empty matches every event.
	Pattern []byte
}

// Adapter listens on one bus.
type Adapter struct {
	api     api
	bus     string
	pattern string // the caller's pattern as compact JSON; "" for everything

	// How Open waits for the rule to go live; tests shorten them.
	probeWait   int           // seconds each look at the queue may take
	openTimeout time.Duration // how long to wait for a probe to arrive

	mu sync.Mutex
	// What exists, so Close knows what to remove. Each is set before the
	// call that creates it: a call whose answer was lost may still have
	// worked, and removing what is not there costs nothing.
	name     string
	token    string // marks this run's probe events
	rule     bool
	targets  bool
	queueURL string
	pending  []broker.Message // caught while Open was still probing
}

// New returns an adapter for the bus, configured from the environment
// and the AWS shared files.
func New(opts Options) (*Adapter, error) {
	s, err := resolve(os.Getenv)
	if err != nil {
		return nil, err
	}
	c, err := newClient(s)
	if err != nil {
		return nil, err
	}
	return newAdapter(c, opts)
}

func newAdapter(calls api, opts Options) (*Adapter, error) {
	if opts.Bus == "" {
		return nil, errors.New("no event bus named")
	}
	pattern, err := CheckPattern(opts.Pattern)
	if err != nil {
		return nil, err
	}
	return &Adapter{api: calls, bus: opts.Bus, pattern: pattern, probeWait: 1, openTimeout: time.Minute}, nil
}

// CheckPattern returns an event pattern as compact JSON, or "" for an
// empty one. EventBridge has the last word on what a pattern may hold;
// this only makes sure it is a JSON object, so a wrong file is caught
// before anything is created.
func CheckPattern(raw []byte) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return "", errors.New("the event pattern is not a JSON object")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return "", err
	}
	return compact.String(), nil
}

// Name implements broker.Adapter.
func (a *Adapter) Name() string { return "eventbridge" }

// Open implements broker.Adapter. If any step fails, what the earlier
// steps created is removed before the error is returned.
func (a *Adapter) Open(ctx context.Context) error {
	err := a.open(ctx)
	if err == nil {
		return nil
	}
	// ctx may be what failed (Ctrl-C while opening), so clean up on a
	// context that outlives it.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if cerr := a.Close(cleanup); cerr != nil {
		return fmt.Errorf("%w (and cleaning up failed: %v)", err, cerr) //nolint:errorlint // one error to wrap; the clean-up's is detail
	}
	return err
}

func (a *Adapter) open(ctx context.Context) error {
	name, token, err := names()
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.name, a.token, a.rule = name, token, true
	a.mu.Unlock()
	ruleARN, err := a.api.PutRule(ctx, a.bus, name, a.rulePattern())
	if err != nil {
		a.unless(err, func() { a.rule = false })
		return err
	}

	url, err := a.api.CreateQueue(ctx, name, map[string]string{
		"Policy": queuePolicy(ruleARN, name),
		// Nothing waits in the queue for long; a leftover empties itself.
		"MessageRetentionPeriod": "3600",
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.queueURL = url
	a.mu.Unlock()
	queueARN, err := a.api.QueueARN(ctx, url)
	if err != nil {
		return err
	}

	a.mu.Lock()
	a.targets = true
	a.mu.Unlock()
	if err := a.api.PutTargets(ctx, a.bus, name, targetID, queueARN); err != nil {
		a.unless(err, func() { a.targets = false })
		return err
	}
	return a.awaitProbe(ctx, url)
}

// unless forgets a thing AWS refused to create: there is nothing to
// remove. Any other failure (a timeout, a dropped connection) leaves it
// in doubt, and Close will try.
func (a *Adapter) unless(err error, forget func()) {
	var refused *apiError
	if errors.As(err, &refused) {
		a.mu.Lock()
		forget()
		a.mu.Unlock()
	}
}

// rulePattern is the caller's pattern, widened to let this run's probe
// events through as well, so the probe travels the very rule and target
// real events will.
func (a *Adapter) rulePattern() string {
	if a.pattern == "" {
		return everything
	}
	probe := fmt.Sprintf(`{"source":[%q],"detail":{"probe":[%q]}}`, probeSource, a.token)
	return `{"$or":[` + a.pattern + `,` + probe + `]}`
}

// awaitProbe is how Open knows events published from now on will be
// caught. EventBridge applies a new rule and target a moment after it
// accepts them, so a successful PutTargets proves nothing: instead,
// publish a probe to the bus and look for it in the queue, again and
// again until one arrives.
func (a *Adapter) awaitProbe(ctx context.Context, url string) error {
	detail := fmt.Sprintf(`{"probe":%q}`, a.token)
	deadline := time.Now().Add(a.openTimeout)
	for {
		if err := a.api.PutEvent(ctx, a.bus, probeSource, probeType, detail); err != nil {
			return fmt.Errorf("publishing a probe event: %w", err)
		}
		msgs, err := a.api.ReceiveMessages(ctx, url, a.probeWait)
		if err != nil {
			return err
		}
		arrived, err := a.take(ctx, url, msgs)
		if err != nil {
			return err
		}
		if arrived {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the rule %s delivered nothing to its queue within %s: is the bus %q in this account and region?", a.name, a.openTimeout, a.bus)
		}
	}
}

// take deletes messages from the queue and keeps those that are not
// probes for Receive. It reports whether a probe was among them. Telling
// a probe from an event is the one time the adapter looks at a body, and
// it looks only for this run's token.
func (a *Adapter) take(ctx context.Context, url string, msgs []queued) (probe bool, err error) {
	if len(msgs) == 0 {
		return false, nil
	}
	now := time.Now().UTC()
	receipts := make([]string, len(msgs))
	var kept []broker.Message
	for i, m := range msgs {
		receipts[i] = m.Receipt
		if strings.Contains(m.Body, a.token) {
			probe = true
			continue
		}
		kept = append(kept, broker.Message{Body: []byte(m.Body), Attributes: map[string]string{}, Received: now})
	}
	if err := a.api.DeleteMessages(ctx, url, receipts); err != nil {
		return probe, err
	}
	a.mu.Lock()
	a.pending = append(a.pending, kept...)
	a.mu.Unlock()
	return probe, nil
}

// Receive implements broker.Adapter: it long-polls the queue and deletes
// what it took. One failed poll is retried; three in a row end the run.
func (a *Adapter) Receive(ctx context.Context) ([]broker.Message, error) {
	for failures := 0; ; {
		if out := a.drain(); len(out) > 0 {
			return out, nil
		}
		a.mu.Lock()
		url := a.queueURL
		a.mu.Unlock()
		if url == "" {
			return nil, errors.New("the adapter is not open")
		}
		msgs, err := a.api.ReceiveMessages(ctx, url, maxWait)
		if err == nil {
			failures = 0
			_, err = a.take(ctx, url, msgs)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if failures++; failures == 3 || gone(err) {
				return nil, err
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
}

func (a *Adapter) drain() []broker.Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.pending
	a.pending = nil
	return out
}

// Close implements broker.Adapter: the target, the rule and the queue go,
// in that order (a rule cannot be deleted while it has targets). Each
// step runs whatever happened to the one before, and a thing already
// gone counts as removed, so Close may be called again after a failure
// and does nothing once everything is gone.
func (a *Adapter) Close(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var errs []error
	if a.targets {
		if err := a.api.RemoveTargets(ctx, a.bus, a.name, targetID); err != nil && !gone(err) {
			errs = append(errs, err)
		} else {
			a.targets = false
		}
	}
	if a.rule {
		if err := a.api.DeleteRule(ctx, a.bus, a.name); err != nil && !gone(err) {
			errs = append(errs, err)
		} else {
			a.rule = false
		}
	}
	if a.queueURL != "" {
		if err := a.api.DeleteQueue(ctx, a.queueURL); err != nil && !gone(err) {
			errs = append(errs, err)
		} else {
			a.queueURL = ""
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w; look for %s on the bus %q and among the SQS queues", errors.Join(errs...), a.name, a.bus)
	}
	return nil
}

// names returns this run's resource name and probe token.
func names() (name, token string, err error) {
	random := make([]byte, 20)
	if _, err := rand.Read(random); err != nil {
		return "", "", err
	}
	return Prefix + hex.EncodeToString(random[:4]), hex.EncodeToString(random[4:]), nil
}

// queuePolicy lets the rule, and nothing else, send to the queue. The
// queue's ARN is needed before the queue exists; it is the rule's with
// the service and resource changed, both being in the caller's account
// and region.
func queuePolicy(ruleARN, queue string) string {
	resource := "*"
	if parts := strings.SplitN(ruleARN, ":", 6); len(parts) == 6 {
		resource = strings.Join([]string{parts[0], parts[1], "sqs", parts[3], parts[4], queue}, ":")
	}
	policy, _ := json.Marshal(map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{{
			"Sid":       "evic",
			"Effect":    "Allow",
			"Principal": map[string]string{"Service": "events.amazonaws.com"},
			"Action":    "sqs:SendMessage",
			"Resource":  resource,
			"Condition": map[string]any{"ArnEquals": map[string]string{"aws:SourceArn": ruleARN}},
		}},
	})
	return string(policy)
}
