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

// errRefused marks an event evic's own ingest route did not take.
var errRefused = errors.New("not ingested")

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
// whether the event holds to the contract it was made from.
func (m *Mock) Example(eventType string, n int, changes map[string]any) (json.RawMessage, *bool, []contracts.Problem, error) {
	made, err := m.make(eventType, n, changes, "mock-0")
	return made.data, made.valid, made.problems, err
}

// made is one event as the mock would publish it.
type made struct {
	data     json.RawMessage
	body     []byte // the CloudEvent, as it is posted
	source   string
	time     string
	valid    *bool
	problems []contracts.Problem
}

// make builds the nth event of a type, with changes laid over its
// payload. A message that describes its data is wrapped in a CloudEvent
// of the mock's own; one that describes the whole CloudEvent is
// published as its contract has it, attributes and all, with the
// mock's id and time.
func (m *Mock) make(eventType string, n int, changes map[string]any, id string) (made, error) {
	data, ok := m.Set.Example(eventType, n)
	if !ok {
		return made{}, ErrNoContract
	}
	if len(changes) > 0 {
		var payload any
		if err := json.Unmarshal(data, &payload); err != nil {
			return made{}, err
		}
		merged, err := json.Marshal(merge(payload, changes))
		if err != nil {
			return made{}, err
		}
		data = merged
	}
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	out := made{data: data, source: m.Source, time: now().UTC().Format(time.RFC3339)}
	if out.source == "" {
		out.source = DefaultSource
	}
	event, described := m.Set.CloudEvent(eventType, n)
	if !described {
		event = map[string]any{}
	}
	theirs, _ := event["source"].(string)
	event["specversion"], event["id"], event["type"], event["time"], event["data"] = "1.0", id, eventType, out.time, data
	for _, source := range []string{out.source, theirs} {
		if source == "" {
			continue
		}
		event["source"] = source
		body, err := json.Marshal(event)
		if err != nil {
			return made{}, err
		}
		out.body, out.source = body, source
		if !described {
			out.valid, out.problems = m.Set.Validate(eventType, data)
			break
		}
		// The contract may fix the source: the mock's own is used unless
		// only the contract's holds.
		if out.valid, out.problems = m.Set.ValidateEvent(eventType, data, body); out.valid == nil || *out.valid {
			break
		}
	}
	if out.problems == nil {
		out.problems = []contracts.Problem{}
	}
	return out, nil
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
	m.mu.Unlock()
	// The id is taken only once the type is known to be one a contract
	// names, so asking for made-up ones neither fills the map nor skips
	// a number.
	if !m.Set.Knows(eventType) {
		return Published{}, ErrNoContract
	}
	id := "mock-" + strconv.FormatInt(m.count.Add(1), 10)
	made, err := m.make(eventType, round, changes, id)
	if err != nil {
		return Published{}, err
	}
	m.mu.Lock()
	m.rounds[eventType]++
	m.mu.Unlock()
	body := made.body
	event := server.Event{ID: id, Type: eventType, Source: made.source, Time: made.time, Data: made.data, Valid: made.valid, Errors: made.problems}
	if status, err := m.post(ctx, *base+"/v1/ingest", body); err != nil || status >= 300 {
		return Published{}, fmt.Errorf("evic did not take the event (status %d): %w", status, errors.Join(err, errRefused))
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
	if !server.Body(w, r, &req, "type, and data (an object laid over the example payload) if wanted") {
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
