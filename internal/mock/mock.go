// Package mock is the stand-in publisher behind evic mock: it makes an
// event for each message of the AsyncAPI contracts it is given, and
// delivers it to a running evic over HTTP, as a real service would, and
// to a consumer under test when one is named. Its route, POST and GET
// /v1/mock, is part of the HTTP API's contract.
package mock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/server"
)

// DefaultSource is who a mocked event says it is from.
const DefaultSource = "evic-mock"

// Mock publishes events made from contracts.
type Mock struct {
	// Set is the contracts the events are made from.
	Set *contracts.Set
	// Source is the events' source; empty is DefaultSource.
	Source string
	// To, when set, is a consumer's address: each event is posted there
	// as well, as a structured CloudEvent.
	To string
	// Client makes the deliveries; nil is one with a ten-second timeout.
	Client *http.Client
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	evic   atomic.Pointer[string] // the base URL of the evic to deliver to
	count  atomic.Int64           // events made so far
	mu     sync.Mutex
	rounds map[string]int // how many of each type, to go round its examples
}

// Listening tells the mock where the evic it publishes to is listening.
// Until it is called there is nowhere to deliver, and Publish says so.
func (m *Mock) Listening(url string) { m.evic.Store(&url) }

// ErrNoContract reports a type no message of the contracts is named after.
var ErrNoContract = errors.New("no contract has a message of that name")

// ErrStarting reports that evic is not listening yet.
var ErrStarting = errors.New("evic is not listening yet")

// Published is one event the mock made, and what became of it.
type Published struct {
	// Event is the event as /v1/events will show it.
	Event server.Event
	// To is how the consumer answered, when there is one.
	To *Delivery
}

// Delivery is the outcome of posting an event to the consumer: the
// status it answered with, or why it could not be reached.
type Delivery struct {
	URL    string `json:"url"`
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Example is what the mock would publish for a type: its payload, and
// whether that payload holds to the contract it was made from.
func (m *Mock) Example(eventType string, n int, changes map[string]any) (json.RawMessage, *bool, []contracts.Problem, error) {
	data, ok := m.Set.Example(eventType, n)
	if !ok {
		return nil, nil, nil, ErrNoContract
	}
	if len(changes) > 0 {
		var payload any
		if err := json.Unmarshal(data, &payload); err != nil {
			return nil, nil, nil, err
		}
		merged, err := json.Marshal(merge(payload, changes))
		if err != nil {
			return nil, nil, nil, err
		}
		data = merged
	}
	valid, problems := m.Set.Validate(eventType, data)
	if problems == nil {
		problems = []contracts.Problem{}
	}
	return data, valid, problems, nil
}

// merge lays changes over a payload: an object is merged key by key,
// and anything else is replaced.
func merge(base any, changes map[string]any) any {
	object, ok := base.(map[string]any)
	if !ok {
		return changes
	}
	for key, value := range changes {
		if inner, isObject := value.(map[string]any); isObject {
			if _, both := object[key].(map[string]any); both {
				object[key] = merge(object[key], inner)
				continue
			}
		}
		object[key] = value
	}
	return object
}

// Publish makes one event of the type, with changes laid over its
// payload, and delivers it to evic and to the consumer.
func (m *Mock) Publish(ctx context.Context, eventType string, changes map[string]any) (Published, error) {
	base := m.evic.Load()
	if base == nil {
		return Published{}, ErrStarting
	}
	m.mu.Lock()
	if m.rounds == nil {
		m.rounds = map[string]int{}
	}
	round := m.rounds[eventType]
	m.rounds[eventType]++
	m.mu.Unlock()
	data, valid, problems, err := m.Example(eventType, round, changes)
	if err != nil {
		return Published{}, err
	}
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	source := m.Source
	if source == "" {
		source = DefaultSource
	}
	event := server.Event{
		ID: "mock-" + strconv.FormatInt(m.count.Add(1), 10), Type: eventType, Source: source,
		Time: now().UTC().Format(time.RFC3339), Data: data, Valid: valid, Errors: problems,
	}
	body, err := json.Marshal(map[string]any{
		"specversion": "1.0", "id": event.ID, "type": event.Type, "source": event.Source, "time": event.Time, "data": event.Data,
	})
	if err != nil {
		return Published{}, err
	}
	if status, err := m.post(ctx, *base+"/v1/ingest", body); err != nil || status >= 300 {
		return Published{}, fmt.Errorf("evic did not take the event (status %d): %w", status, errors.Join(err, ErrStarting))
	}
	out := Published{Event: event}
	if m.To != "" {
		out.To = &Delivery{URL: m.To}
		status, err := m.post(ctx, m.To, body)
		if err != nil {
			out.To.Error = err.Error()
		}
		out.To.Status = status
	}
	return out, nil
}

func (m *Mock) post(ctx context.Context, url string, body []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/cloudevents+json")
	client := m.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// Run publishes one event every interval, going round the contracts'
// types in order, until ctx ends. told hears what became of each.
func (m *Mock) Run(ctx context.Context, every time.Duration, told func(Published, error)) {
	types := m.Set.Types()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for n := 0; ; n++ {
		published, err := m.Publish(ctx, types[n%len(types)], nil)
		if ctx.Err() != nil {
			return
		}
		told(published, err)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// The bodies of /v1/mock. Field order and names are the contract.

type request struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

type publishedBody struct {
	Event server.Event `json:"event"`
	To    *Delivery    `json:"to,omitempty"`
}

type typesBody struct {
	Types []exampleBody `json:"types"`
}

type exampleBody struct {
	Type   string              `json:"type"`
	Data   json.RawMessage     `json:"data"`
	Valid  *bool               `json:"valid"`
	Errors []contracts.Problem `json:"errors"`
}

// Shapes are the bodies /v1/mock reads and writes, by name, for the
// generator that publishes their JSON Schemas (scripts/schemas).
func Shapes() map[string]any {
	return map[string]any{"mock": request{}, "mock-published": publishedBody{}, "mock-types": typesBody{}}
}

// Handler is /v1/mock: GET lists what the mock can publish, and POST
// publishes one event now.
func (m *Mock) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			m.list(w)
		case http.MethodPost:
			m.publish(w, r)
		default:
			w.Header().Set("Allow", "GET, POST")
			server.Fail(w, http.StatusMethodNotAllowed, "method-not-allowed", "", r.URL.Path+" takes GET and POST")
		}
	})
}

func (m *Mock) list(w http.ResponseWriter) {
	body := typesBody{Types: []exampleBody{}}
	for _, name := range m.Set.Types() {
		data, valid, problems, err := m.Example(name, 0, nil)
		if err != nil {
			continue
		}
		body.Types = append(body.Types, exampleBody{Type: name, Data: data, Valid: valid, Errors: problems})
	}
	server.Write(w, http.StatusOK, body)
}

func (m *Mock) publish(w http.ResponseWriter, r *http.Request) {
	var req request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		server.Fail(w, http.StatusBadRequest, "bad-body", "", "the body must be a JSON object with type, and data (an object laid over the example payload) if wanted: "+err.Error())
		return
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		server.Fail(w, http.StatusBadRequest, "bad-body", "", "the body must be one JSON object")
		return
	}
	published, err := m.Publish(r.Context(), req.Type, req.Data)
	switch {
	case errors.Is(err, ErrNoContract):
		server.Fail(w, http.StatusBadRequest, "bad-type", "type", fmt.Sprintf("no contract has a message named %q: the types are %s", req.Type, strings.Join(m.Set.Types(), ", ")))
	case errors.Is(err, ErrStarting):
		server.Fail(w, http.StatusServiceUnavailable, "starting", "", "evic is not listening yet: wait for /v1/health to answer 200")
	case err != nil:
		server.Fail(w, http.StatusInternalServerError, "failed", "", err.Error())
	default:
		server.Write(w, http.StatusOK, publishedBody(published))
	}
}
