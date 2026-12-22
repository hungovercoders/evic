// Package cloudflare listens to a Cloudflare Queue over its HTTP pull
// API. Unlike the AWS adapters it creates nothing: a queue has one kind
// of consumer, so evic pulls a queue that was set up to be pulled, and
// what it hears it takes off the queue.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

// PublicAPI is where Cloudflare's API answers.
const PublicAPI = "https://api.cloudflare.com/client/v4"

const (
	// batch is the most messages one pull asks for, and the most the API gives.
	batch = 100
	// lease is how long a pulled message stays evic's to acknowledge.
	lease = 30 * time.Second
	// largestAnswer is the most of one answer evic reads: a hundred
	// messages of the largest size a queue carries, encoded, with room to
	// spare.
	largestAnswer = 32 << 20
)

// Options configure the adapter.
type Options struct {
	// Queue is the queue's name, or its 32-character ID.
	Queue string
	// Getenv reads the account, the token and the API's address; nil is
	// os.Getenv.
	Getenv func(string) string
}

// Adapter implements broker.Adapter for a Cloudflare Queue.
type Adapter struct {
	queue   string // as it was asked for
	account string
	token   string
	base    string
	http    *http.Client
	// idle is how long to wait after a pull that found nothing: the API
	// answers at once, so the adapter sets the pace. pause is the wait
	// after one that failed. Tests shorten both.
	idle, pause time.Duration

	id   string // the queue's ID, once Open has found it
	name string // its name, which a message with no envelope is known by

	// Acknowledgements that failed in a row, and the one that ended the
	// run; only Receive touches them.
	unacked int
	fatal   error
}

// New returns an adapter for the queue, configured from
// CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN, and
// CLOUDFLARE_API_BASE_URL for a stand-in for the API.
func New(opts Options) (*Adapter, error) {
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	a := &Adapter{
		queue: opts.Queue, account: getenv("CLOUDFLARE_ACCOUNT_ID"), token: getenv("CLOUDFLARE_API_TOKEN"),
		base: strings.TrimRight(getenv("CLOUDFLARE_API_BASE_URL"), "/"),
		idle: time.Second, pause: time.Second,
		// A redirect is not followed: the API answers where it is asked,
		// and following one would carry the token to wherever it pointed.
		http: &http.Client{
			Timeout:       time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	switch {
	case a.queue == "" || strings.ContainsAny(a.queue, "/?#% \t\r\n"):
		return nil, fmt.Errorf("%q is not a queue's name or ID", a.queue)
	case a.account == "":
		return nil, errors.New("no Cloudflare account: set CLOUDFLARE_ACCOUNT_ID")
	case strings.Trim(a.account, "0123456789abcdefABCDEF") != "":
		return nil, errors.New("CLOUDFLARE_ACCOUNT_ID is not an account ID: letters a to f and digits only")
	case a.token == "":
		return nil, errors.New("no Cloudflare API token: set CLOUDFLARE_API_TOKEN to one that may read and write Queues")
	case strings.ContainsAny(a.token, " \t\r\n"):
		return nil, errors.New("CLOUDFLARE_API_TOKEN is not a token: it holds a space or a line break")
	}
	if a.base == "" {
		a.base = PublicAPI
	}
	u, err := url.Parse(a.base)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http"):
		return nil, errors.New("CLOUDFLARE_API_BASE_URL is not an address: give one such as " + PublicAPI)
	case u.Scheme == "http" && broker.Exposed(u.Host):
		return nil, errors.New("CLOUDFLARE_API_BASE_URL would send the token unencrypted to another machine: use https")
	}
	return a, nil
}

// Name implements broker.Adapter.
func (a *Adapter) Name() string { return "cloudflare" }

// Caution implements broker.Cautioner. Pulling is consuming: there is
// no reading a queue and leaving it as it was.
func (a *Adapter) Caution() string {
	return "evic takes each message off the queue " + a.queue + " as it hears it: anything else pulling that queue will not see them"
}

// consumer is one of a queue's consumers, as the API lists them.
type consumer struct {
	Type   string `json:"type"`
	Script string `json:"script_name"`
}

// described is a queue, as the API describes it.
type described struct {
	ID        string     `json:"queue_id"`
	Name      string     `json:"queue_name"`
	Consumers []consumer `json:"consumers"`
}

// isID reports whether the queue was named by its ID.
func isID(queue string) bool {
	return len(queue) == 32 && strings.Trim(queue, "0123456789abcdef") == ""
}

// Open implements broker.Adapter: it finds the queue and checks that it
// is one to pull. It changes nothing there. A queue with a consumer
// Worker is refused, and so is one with no consumer at all: evic does
// not turn pulling on, because that would take the queue from whatever
// was to consume it.
func (a *Adapter) Open(ctx context.Context) error {
	q, err := a.find(ctx)
	if err != nil {
		return err
	}
	if !isID(q.ID) {
		return fmt.Errorf("finding the queue: the answer names no queue ID: what answered may not be Cloudflare's API")
	}
	for _, c := range q.Consumers {
		switch c.Type {
		case "http_pull":
			a.id, a.name = q.ID, q.Name
			return nil
		case "worker":
			return fmt.Errorf("the queue %s is consumed by the Worker %s, and a queue has one kind of consumer: listen to a queue of evic's own, or have the Worker post to /v1/ingest", q.Name, c.Script)
		}
	}
	return fmt.Errorf("the queue %s is not set up to be pulled: run wrangler queues consumer http add %s", q.Name, q.Name)
}

// find looks the queue up, by ID or by name.
func (a *Adapter) find(ctx context.Context) (described, error) {
	if isID(a.queue) {
		var q described
		err := a.call(ctx, "finding the queue", http.MethodGet, "/queues/"+a.queue, nil, &q)
		return q, err
	}
	for page := 1; ; page++ {
		var queues []described
		if err := a.call(ctx, "listing queues", http.MethodGet, fmt.Sprintf("/queues?per_page=100&page=%d", page), nil, &queues); err != nil {
			return described{}, err
		}
		for _, q := range queues {
			if q.Name == a.queue {
				return q, nil
			}
		}
		if len(queues) < 100 || page == 100 {
			return described{}, fmt.Errorf("the account has no queue named %s", a.queue)
		}
	}
}

// pulled is one message of a pull.
type pulled struct {
	Body     string         `json:"body"`
	ID       string         `json:"id"`
	Lease    string         `json:"lease_id"`
	Metadata map[string]any `json:"metadata"`
}

// Receive implements broker.Adapter: it pulls the queue, once a second
// while it is empty, and acknowledges what it took. One failed pull is
// retried; three in a row end the run, and so do three failed
// acknowledgements.
func (a *Adapter) Receive(ctx context.Context) ([]broker.Message, error) {
	if a.id == "" {
		return nil, errors.New("the adapter is not open")
	}
	if a.fatal != nil {
		return nil, a.fatal
	}
	for failures := 0; ; {
		out, err := a.poll(ctx)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(out) > 0 {
			if err == nil {
				a.unacked = 0
			} else if a.unacked++; a.unacked >= 3 {
				a.fatal = err
			}
			return out, nil
		}
		wait := a.idle
		if err != nil {
			var refused *refusal
			if failures++; failures == 3 || (errors.As(err, &refused) && refused.final()) {
				return nil, err
			}
			wait = a.pause
		} else {
			failures = 0
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// poll takes what the queue holds and acknowledges it there. What it
// took is handed on whether or not the acknowledgement succeeds: a
// message the queue hands over again is heard twice, which is better
// than not at all.
func (a *Adapter) poll(ctx context.Context) ([]broker.Message, error) {
	var got struct {
		Messages []pulled `json:"messages"`
	}
	ask := map[string]any{"batch_size": batch, "visibility_timeout_ms": lease.Milliseconds()}
	if err := a.call(ctx, "pulling the queue", http.MethodPost, "/queues/"+a.id+"/messages/pull", ask, &got); err != nil || len(got.Messages) == 0 {
		return nil, err
	}
	now := time.Now().UTC()
	type leased struct {
		Lease string `json:"lease_id"`
	}
	acks := make([]leased, len(got.Messages))
	out := make([]broker.Message, len(got.Messages))
	for i, m := range got.Messages {
		acks[i] = leased{m.Lease}
		attributes := map[string]string{}
		for name, value := range m.Metadata {
			if text, ok := value.(string); ok {
				attributes[strings.ToLower(name)] = text
			}
		}
		body := decode(m.Body, attributes["cf-content-type"])
		attributes[broker.AttrSubject] = a.name
		out[i] = broker.Message{Body: body, Attributes: attributes, Received: now}
	}
	return out, a.call(ctx, "acknowledging messages", http.MethodPost, "/queues/"+a.id+"/messages/ack", map[string]any{"acks": acks}, nil)
}

// decode undoes what the API does to a body so that it fits in JSON:
// json and bytes messages arrive in base64, text as it was sent. A v8
// message is the Workers runtime's own encoding, which nothing outside
// it reads: it is handed on as it came, a string of base64.
func decode(body, contentType string) []byte {
	if contentType == "json" || contentType == "bytes" {
		if raw, err := base64.StdEncoding.DecodeString(body); err == nil {
			return raw
		}
	}
	return []byte(body)
}

// refusal is the API saying no.
type refusal struct {
	doing   string
	status  int
	code    int
	message string
}

func (r *refusal) Error() string {
	switch {
	case r.status == http.StatusUnauthorized || r.status == http.StatusForbidden:
		return fmt.Sprintf("%s: Cloudflare refused the token (HTTP %d: %s): it needs Queues read and write on this account", r.doing, r.status, r.message)
	case r.code != 0:
		return fmt.Sprintf("%s: Cloudflare answered HTTP %d: %s (code %d)", r.doing, r.status, r.message, r.code)
	}
	return fmt.Sprintf("%s: Cloudflare answered HTTP %d: %s", r.doing, r.status, r.message)
}

// final reports whether asking again would be answered the same: the
// token refused, or the queue gone. Too many requests, and a fault on
// Cloudflare's side, pass.
func (r *refusal) final() bool {
	return r.status >= 400 && r.status < 500 && r.status != http.StatusTooManyRequests && r.status != http.StatusRequestTimeout
}

// call makes one request of the account's API and reads the result out
// of Cloudflare's envelope.
func (a *Adapter) call(ctx context.Context, doing, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("%s: %w", doing, err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+"/accounts/"+a.account+path, body)
	if err != nil {
		return fmt.Errorf("%s: %w", doing, err)
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", doing, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, largestAnswer+1))
	if err != nil {
		return fmt.Errorf("%s: %w", doing, err)
	}
	if len(raw) > largestAnswer {
		return fmt.Errorf("%s: the answer is larger than the %d MiB evic will read", doing, largestAnswer>>20)
	}
	return result(doing, resp.StatusCode, raw, out)
}

// result reads an answer's result out of Cloudflare's envelope, or the
// refusal the envelope carries.
func result(doing string, status int, raw []byte, out any) error {
	var answer struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	parsed := json.Unmarshal(raw, &answer)
	if status < 200 || status > 299 || (parsed == nil && !answer.Success) {
		r := &refusal{doing: doing, status: status, message: http.StatusText(status)}
		if len(answer.Errors) > 0 {
			r.code, r.message = answer.Errors[0].Code, answer.Errors[0].Message
		}
		return r
	}
	if parsed != nil {
		return fmt.Errorf("%s: the answer is not JSON: what answered may not be Cloudflare's API", doing)
	}
	if out == nil || len(answer.Result) == 0 || string(answer.Result) == "null" {
		return nil
	}
	if err := json.Unmarshal(answer.Result, out); err != nil {
		return fmt.Errorf("%s: the answer is not what the API documents: %w", doing, err)
	}
	return nil
}

// Close implements broker.Adapter. There is nothing to remove: Open
// created nothing.
func (a *Adapter) Close(context.Context) error { return nil }
