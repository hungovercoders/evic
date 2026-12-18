// Package server is evic's HTTP API. Its routes, parameters, response
// bodies and error codes are the contract with the .http files that call
// it: website/src/content/docs/http-api.md states it and contract_test.go pins it. Within
// /v1 a change may only add; anything else is a new prefix.
package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/filter"
	"github.com/hungovercoders/evic/internal/store"
)

// MaxAbsent is the longest absent window a request may ask for.
const MaxAbsent = 5 * time.Minute

// Server answers queries about the events in a store.
type Server struct {
	Store   *store.Store
	Version string
	// Adapter names what evic is listening with, for /v1/health.
	Adapter string
	// Ingest, when set, receives deliveries at POST /v1/ingest.
	Ingest http.Handler

	ready atomic.Bool
	away  atomic.Bool
}

// Ready marks the adapter as listening: /v1/health answers 503 until it
// is called.
func (s *Server) Ready() { s.ready.Store(true) }

// Away marks the adapter as reconnecting, or as listening again:
// /v1/health answers 503 while it is.
func (s *Server) Away(away bool) { s.away.Store(away) }

// Handler returns the API's routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/events", only(http.MethodGet, s.events))
	mux.HandleFunc("/v1/events/search", only(http.MethodPost, s.search))
	mux.HandleFunc("/v1/health", only(http.MethodGet, s.health))
	if s.Ingest != nil {
		mux.Handle("/v1/ingest", only(http.MethodPost, s.Ingest.ServeHTTP))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, "not-found", "", "there is no "+r.URL.Path+": the API is /v1/events, /v1/events/search and /v1/health")
	})
	return mux
}

// The response bodies. Field order and names are the contract.

type eventsBody struct {
	Count  int         `json:"count"`
	Cursor string      `json:"cursor"`
	Events []Event     `json:"events"`
	Absent *absentBody `json:"absent,omitempty"`
	Gaps   []gapBody   `json:"gaps,omitempty"`
}

// gapBody is a stretch evic was not listening; To is left out while it
// is still away.
type gapBody struct {
	From string `json:"from"`
	To   string `json:"to,omitempty"`
}

// Event is one event as the API, and evic tail, write it.
type Event struct {
	ID     string              `json:"id"`
	Type   string              `json:"type"`
	Source string              `json:"source"`
	Time   string              `json:"time"`
	Data   json.RawMessage     `json:"data"`
	Valid  *bool               `json:"valid"`
	Errors []contracts.Problem `json:"errors"`
}

type absentBody struct {
	Window string `json:"window"`
	Held   bool   `json:"held"`
}

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Param   string `json:"param,omitempty"`
	Message string `json:"message"`
}

type healthBody struct {
	Status   string `json:"status"`
	Version  string `json:"version"`
	Adapter  string `json:"adapter"`
	Buffered int    `json:"buffered"`
}

// Shapes are the bodies the API reads and writes, by name, for the
// generator that publishes their JSON Schemas (scripts/schemas).
func Shapes() map[string]any {
	return map[string]any{
		"events": eventsBody{}, "event": Event{}, "error": errorBody{}, "health": healthBody{}, "search": request{},
	}
}

// request is a query in either transport: the parameters of GET
// /v1/events or the JSON body of POST /v1/events/search.
type request struct {
	Type   string   `json:"type"`
	Where  []string `json:"where"`
	Since  string   `json:"since"`
	Absent string   `json:"absent"`
}

// problem is a refused request: the error code and the parameter at fault.
type problem struct {
	code, param, message string
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	req, bad := fromQuery(r.URL.RawQuery)
	if bad != nil {
		fail(w, http.StatusBadRequest, bad.code, bad.param, bad.message)
		return
	}
	s.answer(w, r, req)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	var req request
	if !Body(w, r, &req, "type, where (an array of <path>:<value> strings), since and absent, all optional") {
		return
	}
	s.answer(w, r, req)
}

func fromQuery(raw string) (request, *problem) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return request{}, &problem{"bad-query", "", "the query string is not valid: " + err.Error()}
	}
	var req request
	for _, name := range slices.Sorted(maps.Keys(values)) {
		v := values[name]
		var single *string
		switch name {
		case "where":
			req.Where = v
			continue
		case "type":
			single = &req.Type
		case "since":
			single = &req.Since
		case "absent":
			single = &req.Absent
		default:
			return req, &problem{"unknown-param", name, fmt.Sprintf("unknown parameter %q: the parameters are type, where, since and absent", name)}
		}
		if len(v) > 1 {
			return req, &problem{"bad-" + name, name, name + " may be given once; where is the parameter that repeats"}
		}
		*single = v[0]
	}
	return req, nil
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request, req request) {
	q := store.Query{Type: req.Type, Since: req.Since}
	if len(req.Where) > MaxWhere {
		fail(w, http.StatusBadRequest, "bad-where", "where", "there are "+strconv.Itoa(len(req.Where))+" conditions, and a question may carry "+strconv.Itoa(MaxWhere))
		return
	}
	for _, text := range req.Where {
		cond, err := filter.Parse(text)
		if err != nil {
			fail(w, http.StatusBadRequest, "bad-where", "where", err.Error())
			return
		}
		q.Where = append(q.Where, cond)
	}
	var window time.Duration
	if req.Absent != "" {
		var err error
		if window, err = time.ParseDuration(req.Absent); err != nil || window <= 0 || window > MaxAbsent {
			fail(w, http.StatusBadRequest, "bad-absent", "absent", fmt.Sprintf("%q is not a window: use a duration such as 500ms or 3s, at most %s", req.Absent, MaxAbsent))
			return
		}
	}

	var (
		records []store.Record
		gaps    []store.Gap
		body    eventsBody
		err     error
	)
	if window > 0 {
		var held bool
		records, body.Cursor, gaps, held, err = s.Store.Absent(r.Context(), q, window)
		body.Absent = &absentBody{Window: window.String(), Held: held}
	} else {
		records, body.Cursor, gaps, err = s.Store.Find(q)
	}
	switch {
	case errors.Is(err, store.ErrCursor):
		fail(w, http.StatusBadRequest, "bad-since", "since", fmt.Sprintf("%q is %v", req.Since, err))
		return
	case err != nil:
		return // the caller went away during an absent window
	case window > 0 && len(records) == 0 && len(gaps) > 0:
		// Nothing matched, but evic was away for part of what was asked
		// about: "nothing was published" is not something it can say.
		fail(w, http.StatusServiceUnavailable, "gap", "", "evic was not listening "+span(gaps[len(gaps)-1])+": it cannot say that nothing was published")
		return
	}
	body.Gaps = gapsOf(gaps)
	body.Count = len(records)
	body.Events = make([]Event, len(records))
	for i, rec := range records {
		body.Events[i] = EventOf(rec)
	}
	write(w, http.StatusOK, body)
}

// gapsOf renders the gaps an answer covers; none is no field at all.
func gapsOf(gaps []store.Gap) []gapBody {
	var out []gapBody
	for _, g := range gaps {
		gap := gapBody{From: stamp(g.From)}
		if !g.To.IsZero() {
			gap.To = stamp(g.To)
		}
		out = append(out, gap)
	}
	return out
}

// stamp writes a time as the API does: RFC 3339, UTC.
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// span says when a gap was, for a message.
func span(g store.Gap) string {
	if g.To.IsZero() {
		return "from " + stamp(g.From) + " and is still reconnecting"
	}
	return "from " + stamp(g.From) + " to " + stamp(g.To)
}

// EventOf renders a stored event.
func EventOf(rec store.Record) Event {
	return Event{ID: rec.ID, Type: rec.Type, Source: rec.Source, Time: rec.Time, Data: rec.Data, Valid: rec.Valid, Errors: rec.Errors}
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	body := healthBody{Status: "ok", Version: s.Version, Adapter: s.Adapter, Buffered: s.Store.Len()}
	status := http.StatusOK
	switch {
	case !s.ready.Load():
		body.Status, status = "starting", http.StatusServiceUnavailable
	case s.away.Load():
		body.Status, status = "reconnecting", http.StatusServiceUnavailable
	}
	write(w, status, body)
}

func only(method string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.Header().Set("Allow", method)
			fail(w, http.StatusMethodNotAllowed, "method-not-allowed", "", r.URL.Path+" takes "+method)
			return
		}
		next(w, r)
	}
}

// Fail writes an error body, for a route served beside the API's own.
func Fail(w http.ResponseWriter, status int, code, param, message string) {
	fail(w, status, code, param, message)
}

// Body reads a request's body, one JSON object of known fields, into
// the value given. Anything else is refused with bad-body, naming the
// fields, and Body reports false.
func Body(w http.ResponseWriter, r *http.Request, into any, fields string) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	var raw json.RawMessage
	err := dec.Decode(&raw)
	if err == nil && !bytes.HasPrefix(raw, []byte("{")) {
		err = errors.New("it is not an object")
	}
	if err == nil {
		strict := json.NewDecoder(bytes.NewReader(raw))
		strict.DisallowUnknownFields()
		err = strict.Decode(into)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, "bad-body", "", "the body must be a JSON object with "+fields+": "+err.Error())
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, "bad-body", "", "the body must be one JSON object")
		return false
	}
	return true
}

// Write writes a JSON body as the API does.
func Write(w http.ResponseWriter, status int, body any) { write(w, status, body) }

func fail(w http.ResponseWriter, status int, code, param, message string) {
	write(w, status, errorBody{Error: errorDetail{Code: code, Param: param, Message: message}})
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(body)
}
