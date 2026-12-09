// Package sns is the adapter for an Amazon SNS topic. A topic cannot be
// read from, only subscribed to, so Open creates a temporary SQS queue
// and subscribes it to the topic, Receive long-polls the queue and Close
// removes both. The queue is named evic-<random>, so a leftover is easy
// to find.
//
// The subscription asks for raw delivery, so the queue holds what was
// published and not SNS's notification around it: the adapter moves the
// message and its attributes on untouched.
//
// It talks to AWS through internal/broker/aws, over signed HTTPS with
// the standard library: there is no SDK in evic.
package sns

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/aws"
)

// Prefix starts the name of the queue the adapter creates.
const Prefix = "evic-"

// fifo ends the name of a FIFO topic, and of the only kind of queue one
// delivers to.
const fifo = ".fifo"

// version is the SNS API's.
const version = "2010-03-31"

// Options say what to listen to.
type Options struct {
	// Topic is the topic's ARN.
	Topic string
}

// api is the handful of SNS and SQS calls the adapter makes. The adapter
// is written against it so its tests can stand a fake in AWS's place.
type api interface {
	aws.Queue
	Subscribe(ctx context.Context, topic, queueARN string) (arn string, err error)
	Unsubscribe(ctx context.Context, arn string) error
}

// client adds the SNS calls to the shared client's SQS ones.
type client struct{ *aws.Client }

func (c client) Subscribe(ctx context.Context, topic, queueARN string) (string, error) {
	var out struct {
		ARN string `xml:"SubscribeResult>SubscriptionArn"`
	}
	err := c.Query(ctx, c.Settings.SNS, "sns", version, "Subscribe", map[string]string{
		"TopicArn": topic, "Protocol": "sqs", "Endpoint": queueARN, "ReturnSubscriptionArn": "true",
		"Attributes.entry.1.key": "RawMessageDelivery", "Attributes.entry.1.value": "true",
	}, &out)
	if err == nil && out.ARN == "" {
		err = errors.New("Subscribe: the answer has no SubscriptionArn")
	}
	return out.ARN, err
}

func (c client) Unsubscribe(ctx context.Context, arn string) error {
	return c.Query(ctx, c.Settings.SNS, "sns", version, "Unsubscribe", map[string]string{"SubscriptionArn": arn}, nil)
}

// Adapter listens on one topic.
type Adapter struct {
	api   api
	topic string        // the ARN
	name  string        // the topic's name, which a message with no envelope is known by
	pause time.Duration // how long to wait after a failed poll; tests shorten it

	// Deletes that failed in a row, and the one that ended the run;
	// only Receive touches them.
	undeleted int
	fatal     error
	doubt     string // the queue a Subscribe that neither succeeded nor was refused named

	mu sync.Mutex
	// What exists, so Close knows what to remove.
	queueURL     string
	subscription string
}

// Check reads a topic's ARN, the only way evic is told of a topic: a
// name alone does not say whose account it is in. It returns the topic's
// name and region.
func Check(topic string) (name, region string, err error) {
	parts := strings.Split(topic, ":")
	if len(parts) != 6 || parts[0] != "arn" || parts[2] != "sns" || parts[3] == "" || parts[4] == "" || parts[5] == "" {
		return "", "", fmt.Errorf("%q is not a topic's ARN, such as arn:aws:sns:eu-west-2:123456789012:orders", topic)
	}
	return parts[5], parts[3], nil
}

// New returns an adapter for the topic, configured from the environment
// and the AWS shared files.
func New(opts Options) (*Adapter, error) {
	c, err := aws.New()
	if err != nil {
		return nil, err
	}
	if _, region, err := Check(opts.Topic); err == nil && region != c.Settings.Region {
		return nil, fmt.Errorf("the topic is in %s and evic is set to %s: set AWS_REGION to the topic's region", region, c.Settings.Region)
	}
	return newAdapter(client{c}, opts)
}

func newAdapter(calls api, opts Options) (*Adapter, error) {
	name, _, err := Check(opts.Topic)
	if err != nil {
		return nil, err
	}
	return &Adapter{api: calls, topic: opts.Topic, name: name, pause: time.Second}, nil
}

// Name implements broker.Adapter.
func (a *Adapter) Name() string { return "sns" }

// Open implements broker.Adapter. If any step fails, what the earlier
// steps created is removed before the error is returned.
//
// It returns once SNS has accepted the subscription, and does not prove
// delivery with a probe as the EventBridge adapter does: a message
// published to a topic goes to every subscriber, and those are other
// people's queues, functions and inboxes.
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
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	queue := Prefix + hex.EncodeToString(random)
	attributes := map[string]string{
		"Policy": aws.QueuePolicy("sns.amazonaws.com", a.topic, queue),
		// Nothing waits in the queue for long; a leftover empties itself.
		"MessageRetentionPeriod": "3600",
	}
	if strings.HasSuffix(a.name, fifo) {
		queue += fifo
		attributes["Policy"] = aws.QueuePolicy("sns.amazonaws.com", a.topic, queue)
		attributes["FifoQueue"] = "true"
	}
	url, err := a.api.CreateQueue(ctx, queue, attributes)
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
	subscription, err := a.api.Subscribe(ctx, a.topic, queueARN)
	if err != nil {
		// A timeout or a dropped connection leaves it in doubt whether
		// SNS subscribed the queue. Close finds out.
		if !aws.Refused(err) {
			a.mu.Lock()
			a.doubt = queueARN
			a.mu.Unlock()
		}
		return err
	}
	a.mu.Lock()
	a.subscription = subscription
	a.mu.Unlock()
	return nil
}

// Receive implements broker.Adapter: it long-polls the queue and deletes
// what it took. One failed poll is retried; three in a row end the run,
// and so do three failed deletes.
func (a *Adapter) Receive(ctx context.Context) ([]broker.Message, error) {
	a.mu.Lock()
	url := a.queueURL
	a.mu.Unlock()
	if url == "" {
		return nil, errors.New("the adapter is not open")
	}
	if a.fatal != nil {
		return nil, a.fatal
	}
	for failures := 0; ; {
		out, err := a.poll(ctx, url)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(out) > 0 {
			a.deleted(len(out), err)
			return out, nil
		}
		if err == nil {
			failures = 0
			continue
		}
		if failures++; failures == 3 || aws.Gone(err) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(a.pause):
		}
	}
}

// deleted counts deletes that failed in a row. Three end the run, at
// the next Receive: a queue that cannot be emptied hands the same
// messages over for ever.
func (a *Adapter) deleted(messages int, err error) {
	switch {
	case messages == 0:
	case err == nil:
		a.undeleted = 0
	default:
		if a.undeleted++; a.undeleted >= 3 {
			a.fatal = err
		}
	}
}

// poll takes what the queue holds and deletes it there. What it took
// is handed on whether or not the delete succeeds: a message the queue
// hands over again is heard twice, which is better than not at all.
func (a *Adapter) poll(ctx context.Context, url string) ([]broker.Message, error) {
	msgs, err := a.api.ReceiveMessages(ctx, url, aws.MaxWait)
	if err != nil || len(msgs) == 0 {
		return nil, err
	}
	now := time.Now().UTC()
	receipts := make([]string, len(msgs))
	out := make([]broker.Message, len(msgs))
	for i, m := range msgs {
		receipts[i] = m.Receipt
		attributes := map[string]string{}
		for name, value := range m.Attributes {
			attributes[strings.ToLower(name)] = value.StringValue
		}
		attributes[broker.AttrSubject] = a.name
		out[i] = broker.Message{Body: []byte(m.Body), Attributes: attributes, Received: now}
	}
	return out, a.api.DeleteMessages(ctx, url, receipts)
}

// Close implements broker.Adapter: the subscription goes, then the
// queue. Each step runs whatever happened to the one before, and a thing
// already gone counts as removed, so Close may be called again after a
// failure and does nothing once everything is gone.
func (a *Adapter) Close(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var errs []error
	if a.subscription == "" && a.doubt != "" {
		// Subscribing again is how SNS says what the first call did: it
		// answers with the subscription there is, or makes the one that
		// is then removed.
		if arn, err := a.api.Subscribe(ctx, a.topic, a.doubt); err == nil {
			a.subscription = arn
		} else if !aws.Refused(err) {
			errs = append(errs, err)
		}
		if len(errs) == 0 {
			a.doubt = ""
		}
	}
	if a.subscription != "" {
		if err := a.api.Unsubscribe(ctx, a.subscription); err != nil && !aws.Gone(err) {
			errs = append(errs, err)
		} else {
			a.subscription = ""
		}
	}
	if a.queueURL != "" {
		if err := a.api.DeleteQueue(ctx, a.queueURL); err != nil && !aws.Gone(err) {
			errs = append(errs, err)
		} else {
			a.queueURL = ""
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w; look for an %s queue among the SQS queues and its subscription on the topic %s", errors.Join(errs...), Prefix, a.name)
	}
	return nil
}
