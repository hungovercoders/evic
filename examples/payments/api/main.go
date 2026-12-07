// Command api is the payments example's service: a few endpoints that
// change a payment's state and publish an event when they do. It exists
// to give evic something to catch; see ../README.md.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"
)

type payment struct {
	ID       string  `json:"id"`
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	Status   string  `json:"status"`
}

type api struct {
	eventsURL string

	mu       sync.Mutex
	payments map[string]*payment
}

func main() {
	addr := env("PAYMENTS_ADDR", "127.0.0.1:4020")
	a := &api{eventsURL: env("EVENTS_URL", "http://127.0.0.1:4010/v1/ingest"), payments: map[string]*payment{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /payments", a.create)
	mux.HandleFunc("POST /payments/{id}/settle", a.transition("settled", "PaymentSettled"))
	mux.HandleFunc("POST /payments/{id}/cancel", a.transition("cancelled", "PaymentCancelled"))
	log.Printf("payments api on http://%s, publishing to %s", addr, a.eventsURL)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func (a *api) create(w http.ResponseWriter, r *http.Request) {
	var p payment
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.Amount <= 0 || p.Currency == "" {
		reply(w, http.StatusBadRequest, map[string]string{"error": "a payment needs an amount above zero and a currency"})
		return
	}
	p.ID, p.Status = newID(), "pending"
	a.mu.Lock()
	a.payments[p.ID] = &p
	a.mu.Unlock()
	reply(w, http.StatusCreated, p)
}

// transition moves a pending payment to a final status and publishes the
// event that says so.
func (a *api) transition(status, eventType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		p, ok := a.payments[r.PathValue("id")]
		if !ok || p.Status != "pending" {
			a.mu.Unlock()
			if !ok {
				reply(w, http.StatusNotFound, map[string]string{"error": "no such payment"})
			} else {
				reply(w, http.StatusConflict, map[string]string{"error": "the payment is already " + p.Status})
			}
			return
		}
		p.Status = status
		snapshot := *p
		a.mu.Unlock()
		// Published after the response, as a real service's outbox would:
		// the test has to wait for the event, not assume it.
		go a.publish(eventType, snapshot)
		reply(w, http.StatusOK, snapshot)
	}
}

// publish sends a CloudEvent to evic. With an event bus in between, this
// would be the bus's PutEvents call and evic would be listening on the bus.
func (a *api) publish(eventType string, p payment) {
	time.Sleep(200 * time.Millisecond)
	event := map[string]any{
		"specversion": "1.0",
		"id":          newID(),
		"type":        eventType,
		"source":      "payments-api",
		"time":        time.Now().UTC().Format(time.RFC3339Nano),
		"data":        map[string]any{"paymentId": p.ID, "amount": p.Amount, "currency": p.Currency},
	}
	body, _ := json.Marshal(event)
	resp, err := http.Post(a.eventsURL, "application/cloudevents+json", bytes.NewReader(body)) //nolint:gosec // the URL is this example's own configuration
	if err != nil {
		log.Printf("publishing %s: %v", eventType, err)
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		log.Printf("publishing %s: %s", eventType, resp.Status)
	}
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "p-" + hex.EncodeToString(b)
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
