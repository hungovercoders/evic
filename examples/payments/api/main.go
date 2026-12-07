// Command api is the payments example's service: a few endpoints that
// change a payment's state and publish an event to an EventBridge bus
// when they do. It exists to give evic something to catch; see
// ../README.md.
package main

import (
	"context"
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
	bus *bus

	mu       sync.Mutex
	payments map[string]*payment
}

func main() {
	addr := env("PAYMENTS_ADDR", "127.0.0.1:4020")
	events, err := newBus(env("EVENT_BUS", "payments"))
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := events.create(ctx); err != nil {
		log.Fatalf("creating the bus %s: %v", events.name, err)
	}
	cancel()
	a := &api{bus: events, payments: map[string]*payment{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /payments", a.create)
	mux.HandleFunc("POST /payments/{id}/settle", a.transition("settled", "PaymentSettled"))
	mux.HandleFunc("POST /payments/{id}/cancel", a.transition("cancelled", "PaymentCancelled"))
	log.Printf("payments api on http://%s, publishing to the bus %s at %s", addr, events.name, events.endpoint)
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

// publish puts the event on the bus, which is all the API knows: who is
// listening, evic included, is the bus's business.
func (a *api) publish(eventType string, p payment) {
	time.Sleep(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	detail := map[string]any{"paymentId": p.ID, "amount": p.Amount, "currency": p.Currency}
	if err := a.bus.put(ctx, "payments-api", eventType, detail); err != nil {
		log.Printf("publishing %s: %v", eventType, err)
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
