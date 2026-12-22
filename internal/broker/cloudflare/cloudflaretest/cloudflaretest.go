// Package cloudflaretest is a stand-in for the part of Cloudflare's API
// the adapter uses, written from the API reference: listing and
// describing queues, pulling and acknowledging. There is no emulator of
// the pull API to run instead.
package cloudflaretest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// Account and Token are what the stand-in answers to.
const (
	Account = "0123456789abcdef0123456789abcdef"
	Token   = "cf-test-token"
)

// Queue is a queue of the account.
type Queue struct {
	Name string
	// Consumer is "http_pull", "worker" or "" for none.
	Consumer string
}

// Server is the stand-in.
type Server struct {
	URL string
	srv *httptest.Server

	mu      sync.Mutex
	queues  []Queue
	waiting map[string][]message // by queue ID
	leased  map[string]string    // lease ID to queue ID
	next    int
	// Fail, when set, answers a call instead: its arguments are the
	// method and the path after the account. Returning 0 lets the call
	// through.
	Fail func(method, path string) (status int, body string)

	Pulls int      // how many pulls were answered
	Acked []string // the lease IDs acknowledged, in order
}

type message struct {
	Body     string            `json:"body"`
	ID       string            `json:"id"`
	Lease    string            `json:"lease_id"`
	Attempts int               `json:"attempts"`
	Stamp    int64             `json:"timestamp_ms"`
	Metadata map[string]string `json:"metadata"`
}

// ID is the ID the stand-in gives the nth queue.
func ID(n int) string { return fmt.Sprintf("%032x", n+1) }

// Start serves the account's queues.
func Start(queues ...Queue) *Server {
	s := &Server{queues: queues, waiting: map[string][]message{}, leased: map[string]string{}}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	s.URL = s.srv.URL
	return s
}

// Close stops the stand-in.
func (s *Server) Close() { s.srv.Close() }

// Send puts a message on a queue as a producer would, with the content
// type it was sent as: json, bytes, text or v8.
func (s *Server) Send(queue, contentType, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, q := range s.queues {
		if q.Name != queue {
			continue
		}
		if contentType != "text" {
			body = base64.StdEncoding.EncodeToString([]byte(body))
		}
		s.next++
		s.waiting[ID(i)] = append(s.waiting[ID(i)], message{
			Body: body, ID: fmt.Sprintf("m-%d", s.next), Attempts: 1, Stamp: 1710950954154,
			Metadata: map[string]string{"CF-Content-Type": contentType, "CF-sourceMessageSource": "worker"},
		})
		return
	}
	panic("no queue " + queue)
}

// Counts reports how many pulls were answered and how many messages
// acknowledged.
func (s *Server) Counts() (pulls, acked int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Pulls, len(s.Acked)
}

func envelope(w http.ResponseWriter, status int, result any, errs ...string) {
	type problem struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	problems := []problem{}
	for _, e := range errs {
		problems = append(problems, problem{10000 + status, e})
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": len(errs) == 0, "errors": problems, "messages": []string{}, "result": result})
}

func (s *Server) describe(i int) map[string]any {
	q := s.queues[i]
	consumers := []map[string]any{}
	switch q.Consumer {
	case "http_pull":
		consumers = append(consumers, map[string]any{"type": "http_pull", "queue_name": q.Name, "consumer_id": ID(100 + i)})
	case "worker":
		consumers = append(consumers, map[string]any{"type": "worker", "queue_name": q.Name, "script_name": q.Name + "-consumer"})
	}
	return map[string]any{"queue_id": ID(i), "queue_name": q.Name, "consumers": consumers, "consumers_total_count": len(consumers)}
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path, ok := strings.CutPrefix(r.URL.Path, "/accounts/"+Account)
	if !ok {
		envelope(w, http.StatusNotFound, nil, "Account not found")
		return
	}
	if s.Fail != nil {
		if status, body := s.Fail(r.Method, path); status != 0 {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
	}
	if r.Header.Get("Authorization") != "Bearer "+Token {
		envelope(w, http.StatusForbidden, nil, "Authentication error")
		return
	}
	s.route(w, r, path)
}

// route answers a call the account may make.
func (s *Server) route(w http.ResponseWriter, r *http.Request, path string) {
	if path == "/queues" && r.Method == http.MethodGet {
		all := []map[string]any{}
		for i := range s.queues {
			all = append(all, s.describe(i))
		}
		envelope(w, http.StatusOK, all)
		return
	}
	id, rest, _ := strings.Cut(strings.TrimPrefix(path, "/queues/"), "/")
	index := -1
	for i := range s.queues {
		if ID(i) == id {
			index = i
		}
	}
	if index < 0 {
		envelope(w, http.StatusNotFound, nil, "Queue does not exist")
		return
	}
	switch {
	case rest == "" && r.Method == http.MethodGet:
		envelope(w, http.StatusOK, s.describe(index))
	case rest == "messages/pull" && r.Method == http.MethodPost:
		s.pull(w, r, index)
	case rest == "messages/ack" && r.Method == http.MethodPost:
		s.ack(w, r)
	default:
		envelope(w, http.StatusNotFound, nil, "No route for that URI")
	}
}

func (s *Server) pull(w http.ResponseWriter, r *http.Request, index int) {
	var ask struct {
		Batch int `json:"batch_size"`
	}
	if err := json.NewDecoder(r.Body).Decode(&ask); err != nil || ask.Batch < 1 || ask.Batch > 100 {
		envelope(w, http.StatusBadRequest, nil, "Invalid request body")
		return
	}
	if s.queues[index].Consumer != "http_pull" {
		envelope(w, http.StatusConflict, nil, "Queue is not configured for HTTP pull")
		return
	}
	id := ID(index)
	n := min(ask.Batch, len(s.waiting[id]))
	out := s.waiting[id][:n]
	s.waiting[id] = s.waiting[id][n:]
	for i := range out {
		out[i].Lease = "lease-" + out[i].ID
		s.leased[out[i].Lease] = id
	}
	s.Pulls++
	envelope(w, http.StatusOK, map[string]any{"message_backlog_count": len(s.waiting[id]), "messages": out})
}

func (s *Server) ack(w http.ResponseWriter, r *http.Request) {
	var ask struct {
		Acks []struct {
			Lease string `json:"lease_id"`
		} `json:"acks"`
	}
	if err := json.NewDecoder(r.Body).Decode(&ask); err != nil {
		envelope(w, http.StatusBadRequest, nil, "Invalid request body")
		return
	}
	for _, a := range ask.Acks {
		if _, ok := s.leased[a.Lease]; !ok {
			envelope(w, http.StatusBadRequest, nil, "Invalid lease ID")
			return
		}
		delete(s.leased, a.Lease)
		s.Acked = append(s.Acked, a.Lease)
	}
	envelope(w, http.StatusOK, map[string]any{"ackCount": len(ask.Acks), "retryCount": 0, "warnings": []string{}})
}
