// Package webhook is the adapter with no bus behind it: events are
// delivered to evic over HTTP, by the service under test, an EventBridge
// API destination or an SNS HTTP subscription.
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/envelope"
)

// MaxBody is the largest delivery the adapter accepts.
const MaxBody = 1 << 20

// Adapter queues what its Handler is sent until Receive takes it.
type Adapter struct {
	mu     sync.Mutex
	queue  []broker.Message
	wake   chan struct{}
	closed bool
}

// New returns a webhook adapter.
func New() *Adapter {
	return &Adapter{wake: make(chan struct{}, 1)}
}

// Name implements broker.Adapter.
func (a *Adapter) Name() string { return "webhook" }

// Open implements broker.Adapter. There is nothing to create.
func (a *Adapter) Open(context.Context) error { return nil }

// Receive implements broker.Adapter.
func (a *Adapter) Receive(ctx context.Context) ([]broker.Message, error) {
	for {
		a.mu.Lock()
		if len(a.queue) > 0 {
			out := a.queue
			a.queue = nil
			a.mu.Unlock()
			return out, nil
		}
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-a.wake:
		}
	}
}

// Close implements broker.Adapter. Deliveries after it are refused.
func (a *Adapter) Close(context.Context) error {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	return nil
}

// Handler accepts deliveries: one JSON event, a JSON array of them, or a
// binary-mode CloudEvent whose attributes travel as ce-* headers.
func (a *Adapter) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
		if err != nil {
			refuse(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the body is larger than %d bytes", MaxBody))
			return
		}
		msgs, err := split(body, attributes(r.Header))
		if err != nil {
			refuse(w, http.StatusBadRequest, err.Error())
			return
		}
		// A delivery evic could not read is refused here, so the sender
		// is told instead of the event vanishing.
		for i, m := range msgs {
			if _, err := envelope.Read(m); err != nil {
				refuse(w, http.StatusBadRequest, fmt.Sprintf("event %d: %v", i, err))
				return
			}
		}
		if !a.enqueue(msgs) {
			refuse(w, http.StatusServiceUnavailable, "evic is shutting down")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprintf(w, "{\"accepted\":%d}\n", len(msgs))
	})
}

func (a *Adapter) enqueue(msgs []broker.Message) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return false
	}
	a.queue = append(a.queue, msgs...)
	select {
	case a.wake <- struct{}{}:
	default:
	}
	return true
}

// split turns one delivery into messages: an array is a batch, anything
// else is one event.
func split(body []byte, attrs map[string]string) ([]broker.Message, error) {
	now := time.Now().UTC()
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, errors.New("the body is empty")
	}
	if trimmed[0] != '[' || attrs["ce-specversion"] != "" {
		return []broker.Message{{Body: trimmed, Attributes: attrs, Received: now}}, nil
	}
	var batch []json.RawMessage
	if err := json.Unmarshal(trimmed, &batch); err != nil {
		return nil, fmt.Errorf("the body is not JSON: %w", err)
	}
	if len(batch) == 0 {
		return nil, errors.New("the batch is empty")
	}
	msgs := make([]broker.Message, len(batch))
	for i, raw := range batch {
		msgs[i] = broker.Message{Body: raw, Attributes: attrs, Received: now}
	}
	return msgs, nil
}

func attributes(h http.Header) map[string]string {
	attrs := map[string]string{}
	for name, values := range h {
		lower := strings.ToLower(name)
		if (strings.HasPrefix(lower, "ce-") || lower == "content-type") && len(values) > 0 {
			attrs[lower] = values[0]
		}
	}
	return attrs
}

func refuse(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": "bad-event", "message": message},
	})
}
