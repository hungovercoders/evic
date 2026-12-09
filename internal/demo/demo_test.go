package demo

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/envelope"
)

// The story is what the docs say it is: each round has one event that
// breaks its contract, one no contract covers, and no PaymentFailed.
func TestTheStoryIsCheckedAgainstItsContract(t *testing.T) {
	set, err := Contracts()
	if err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	want := []struct {
		kind  string
		valid *bool
	}{
		{"PaymentRequested", &yes}, {"PaymentSettled", &yes}, {"ReceiptEmailed", nil},
		{"PaymentRequested", &yes}, {"PaymentSettled", &no}, {"PaymentRefunded", &yes},
	}
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	seen := map[string]bool{}
	for n := range 3 * steps {
		ev, err := envelope.Read(broker.Message{Body: Event(n, now), Received: now})
		if err != nil {
			t.Fatalf("event %d: %v", n, err)
		}
		w := want[n%steps]
		valid, problems := set.Validate(ev.Type, ev.Data)
		if ev.Type != w.kind || (valid == nil) != (w.valid == nil) || (valid != nil && *valid != *w.valid) {
			t.Errorf("event %d is a %s, valid %v (%v); want a %s, valid %v", n, ev.Type, valid, problems, w.kind, w.valid)
		}
		if ev.Source != Source || ev.Time != "2026-12-09T10:00:00Z" || seen[ev.ID] {
			t.Errorf("event %d: %+v", n, ev)
		}
		seen[ev.ID] = true
	}
	again := Event(7, now)
	if string(Event(7, now)) != string(again) {
		t.Error("the same step gave two different events")
	}
}

func TestPublishDeliversUntilItsContextEnds(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var ev struct{ ID string }
		_ = json.Unmarshal(raw, &ev)
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/v1/ingest" && r.Header.Get("Content-Type") == "application/cloudevents+json" {
			got = append(got, ev.ID)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { Publish(ctx, srv.URL, 5*time.Millisecond); close(done) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("three events were not delivered in five seconds")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Publish went on after its context ended")
	}
	mu.Lock()
	defer mu.Unlock()
	if got[0] != "demo-1" || got[1] != "demo-2" || got[2] != "demo-3" {
		t.Errorf("delivered %v", got[:3])
	}
}
