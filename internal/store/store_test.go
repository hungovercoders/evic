package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/envelope"
	"github.com/hungovercoders/evic/internal/filter"
)

func event(typ, data string) envelope.Event {
	return envelope.Event{Type: typ, Source: "test", Time: "2026-12-07T10:00:00Z", Data: json.RawMessage(data)}
}

func where(t *testing.T, conds ...string) []filter.Cond {
	t.Helper()
	var out []filter.Cond
	for _, c := range conds {
		cond, err := filter.Parse(c)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, cond)
	}
	return out
}

func TestFind(t *testing.T) {
	s := New(10)
	s.Add(event("PaymentSettled", `{"paymentId":"p-1","currency":"GBP"}`), nil, nil)
	s.Add(event("PaymentSettled", `{"paymentId":"p-2","currency":"GBP"}`), nil, nil)
	s.Add(event("PaymentFailed", `{"paymentId":"p-1","currency":"GBP"}`), nil, nil)

	count := func(q Query) int {
		t.Helper()
		got, _, err := s.Find(q)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	if n := count(Query{}); n != 3 {
		t.Errorf("no filter: %d events, want 3", n)
	}
	if n := count(Query{Type: "PaymentSettled"}); n != 2 {
		t.Errorf("by type: %d events, want 2", n)
	}
	if n := count(Query{Where: where(t, "data.paymentId:p-1")}); n != 2 {
		t.Errorf("one condition: %d events, want 2", n)
	}
	// Conditions are ANDed, with each other and with the type.
	if n := count(Query{Type: "PaymentSettled", Where: where(t, "data.paymentId:p-1", "data.currency:GBP")}); n != 1 {
		t.Errorf("type and two conditions: %d events, want 1", n)
	}
	if n := count(Query{Where: where(t, "data.paymentId:p-1", "data.currency:EUR")}); n != 0 {
		t.Errorf("one condition failing: %d events, want 0", n)
	}
	got, _, _ := s.Find(Query{})
	if got[0].ID != "evic-1" || got[2].ID != "evic-3" {
		t.Errorf("events are not oldest first with generated ids: %s … %s", got[0].ID, got[2].ID)
	}
	if got[0].Errors == nil {
		t.Error("Errors is nil: it must render as [] rather than null")
	}
}

func TestCursor(t *testing.T) {
	s := New(10)
	s.Add(event("A", `{}`), nil, nil)
	_, cursor, _ := s.Find(Query{})
	if got, _, _ := s.Find(Query{Since: cursor}); len(got) != 0 {
		t.Errorf("since the latest cursor: %d events, want 0", len(got))
	}
	s.Add(event("B", `{}`), nil, nil)
	got, _, err := s.Find(Query{Since: cursor})
	if err != nil || len(got) != 1 || got[0].Type != "B" {
		t.Errorf("since the cursor: %v %v, want only B", got, err)
	}
	if got, _, _ := s.Find(Query{Since: Start}); len(got) != 2 {
		t.Errorf("since start: %d events, want 2", len(got))
	}
	// The cursor moves with everything heard, not only with what matched.
	_, c2, _ := s.Find(Query{Type: "nothing"})
	if got, _, _ := s.Find(Query{Since: c2}); len(got) != 0 {
		t.Errorf("a cursor from an empty result still let %d events through", len(got))
	}
	for _, bad := range []string{"1", "nonsense", "x.1", cursor + "x", New(1).cursor()} {
		if _, _, err := s.Find(Query{Since: bad}); !errors.Is(err, ErrCursor) {
			t.Errorf("since %q: %v, want ErrCursor", bad, err)
		}
	}
}

func TestCapacity(t *testing.T) {
	s := New(2)
	for _, typ := range []string{"A", "B", "C"} {
		s.Add(event(typ, `{}`), nil, nil)
	}
	got, _, _ := s.Find(Query{})
	if len(got) != 2 || got[0].Type != "B" || got[1].Type != "C" || s.Len() != 2 {
		t.Errorf("kept %v, want the latest two", got)
	}
}

func TestAbsentHolds(t *testing.T) {
	s := New(10)
	s.Add(event("Other", `{}`), nil, nil)
	start := time.Now()
	got, _, held, err := s.Absent(context.Background(), Query{Type: "PaymentSettled"}, 60*time.Millisecond)
	if err != nil || !held || len(got) != 0 {
		t.Fatalf("got %v held=%v err=%v, want a held window", got, held, err)
	}
	if waited := time.Since(start); waited < 60*time.Millisecond {
		t.Errorf("returned after %s, before the window closed", waited)
	}
}

func TestAbsentSeesAnEventAlreadyHeld(t *testing.T) {
	s := New(10)
	s.Add(event("PaymentSettled", `{}`), nil, nil)
	start := time.Now()
	got, _, held, _ := s.Absent(context.Background(), Query{Type: "PaymentSettled"}, 5*time.Second)
	if held || len(got) != 1 || time.Since(start) > time.Second {
		t.Errorf("got %d events held=%v after %s, want the held event at once", len(got), held, time.Since(start))
	}
}

func TestAbsentSeesAnEventDuringTheWindow(t *testing.T) {
	s := New(10)
	_, cursor, _ := s.Find(Query{})
	go func() {
		time.Sleep(30 * time.Millisecond)
		s.Add(event("Other", `{}`), nil, nil) // wakes the watcher, matches nothing
		time.Sleep(30 * time.Millisecond)
		s.Add(event("PaymentSettled", `{"paymentId":"p-1"}`), nil, nil)
	}()
	start := time.Now()
	got, _, held, err := s.Absent(context.Background(), Query{Type: "PaymentSettled", Since: cursor}, 5*time.Second)
	if err != nil || held || len(got) != 1 {
		t.Fatalf("got %v held=%v err=%v, want the event that arrived", got, held, err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the window was waited out although an event arrived")
	}
}

func TestAbsentIgnoresEventsBeforeTheCursor(t *testing.T) {
	s := New(10)
	s.Add(event("PaymentSettled", `{}`), nil, nil)
	_, cursor, _ := s.Find(Query{})
	_, _, held, _ := s.Absent(context.Background(), Query{Type: "PaymentSettled", Since: cursor}, 40*time.Millisecond)
	if !held {
		t.Error("an event from before the cursor broke the window")
	}
}

func TestAbsentStopsWhenTheCallerLeaves(t *testing.T) {
	s := New(10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, held, err := s.Absent(ctx, Query{}, time.Minute); held || !errors.Is(err, context.Canceled) {
		t.Errorf("held=%v err=%v, want context.Canceled", held, err)
	}
}
