package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/contracts"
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
		got, _, _, err := s.Find(q)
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
	got, _, _, _ := s.Find(Query{})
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
	_, cursor, _, _ := s.Find(Query{})
	if got, _, _, _ := s.Find(Query{Since: cursor}); len(got) != 0 {
		t.Errorf("since the latest cursor: %d events, want 0", len(got))
	}
	s.Add(event("B", `{}`), nil, nil)
	got, _, _, err := s.Find(Query{Since: cursor})
	if err != nil || len(got) != 1 || got[0].Type != "B" {
		t.Errorf("since the cursor: %v %v, want only B", got, err)
	}
	if got, _, _, _ := s.Find(Query{Since: Start}); len(got) != 2 {
		t.Errorf("since start: %d events, want 2", len(got))
	}
	// The cursor moves with everything heard, not only with what matched.
	_, c2, _, _ := s.Find(Query{Type: "nothing"})
	if got, _, _, _ := s.Find(Query{Since: c2}); len(got) != 0 {
		t.Errorf("a cursor from an empty result still let %d events through", len(got))
	}
	for _, bad := range []string{"1", "nonsense", "x.1", cursor + "x", New(1).cursor()} {
		if _, _, _, err := s.Find(Query{Since: bad}); !errors.Is(err, ErrCursor) {
			t.Errorf("since %q: %v, want ErrCursor", bad, err)
		}
	}
}

func TestCapacity(t *testing.T) {
	s := New(2)
	for _, typ := range []string{"A", "B", "C"} {
		s.Add(event(typ, `{}`), nil, nil)
	}
	got, _, _, _ := s.Find(Query{})
	if len(got) != 2 || got[0].Type != "B" || got[1].Type != "C" || s.Len() != 2 {
		t.Errorf("kept %v, want the latest two", got)
	}
}

func TestAbsentHolds(t *testing.T) {
	s := New(10)
	s.Add(event("Other", `{}`), nil, nil)
	start := time.Now()
	got, _, _, held, err := s.Absent(context.Background(), Query{Type: "PaymentSettled"}, 60*time.Millisecond)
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
	got, _, _, held, _ := s.Absent(context.Background(), Query{Type: "PaymentSettled"}, 5*time.Second)
	if held || len(got) != 1 || time.Since(start) > time.Second {
		t.Errorf("got %d events held=%v after %s, want the held event at once", len(got), held, time.Since(start))
	}
}

func TestAbsentSeesAnEventDuringTheWindow(t *testing.T) {
	s := New(10)
	_, cursor, _, _ := s.Find(Query{})
	go func() {
		time.Sleep(30 * time.Millisecond)
		s.Add(event("Other", `{}`), nil, nil) // wakes the watcher, matches nothing
		time.Sleep(30 * time.Millisecond)
		s.Add(event("PaymentSettled", `{"paymentId":"p-1"}`), nil, nil)
	}()
	start := time.Now()
	got, _, _, held, err := s.Absent(context.Background(), Query{Type: "PaymentSettled", Since: cursor}, 5*time.Second)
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
	_, cursor, _, _ := s.Find(Query{})
	_, _, _, held, _ := s.Absent(context.Background(), Query{Type: "PaymentSettled", Since: cursor}, 40*time.Millisecond)
	if !held {
		t.Error("an event from before the cursor broke the window")
	}
}

func TestAbsentStopsWhenTheCallerLeaves(t *testing.T) {
	s := New(10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, held, err := s.Absent(ctx, Query{}, time.Minute); held || !errors.Is(err, context.Canceled) {
		t.Errorf("held=%v err=%v, want context.Canceled", held, err)
	}
}

func TestGaps(t *testing.T) {
	s := New(10)
	s.Add(event("A", `{}`), nil, nil)
	_, before, _, _ := s.Find(Query{})
	lost, back := time.Unix(100, 0), time.Unix(103, 0)

	s.Lost(lost)
	s.Lost(lost.Add(time.Second)) // already away: the gap began when it began
	_, during, gaps, _ := s.Find(Query{Since: before})
	if len(gaps) != 1 || !gaps[0].From.Equal(lost) || !gaps[0].To.IsZero() {
		t.Fatalf("while away: %+v, want one open gap from %v", gaps, lost)
	}

	s.Recovered(back)
	_, after, _, _ := s.Find(Query{})
	for name, c := range map[string]string{"before": before, "during": during, "start": Start} {
		_, _, gaps, _ := s.Find(Query{Since: c})
		if len(gaps) != 1 || !gaps[0].To.Equal(back) {
			t.Errorf("a cursor taken %s the gap: %+v, want the gap", name, gaps)
		}
	}
	if _, _, gaps, _ := s.Find(Query{Since: after}); len(gaps) != 0 {
		t.Errorf("a cursor taken after the gap covers it: %+v", gaps)
	}

	// The sequence moved on, but an event with no id is still numbered
	// by how many were heard.
	if rec := s.Add(event("B", `{}`), nil, nil); rec.ID != "evic-2" {
		t.Errorf("id = %q, want evic-2", rec.ID)
	}
	if got, _, _, _ := s.Find(Query{Since: after}); len(got) != 1 {
		t.Errorf("an event after the gap: %d found, want 1", len(got))
	}
}

func TestResumedForgetsTheGap(t *testing.T) {
	s := New(10)
	s.Lost(time.Unix(100, 0))
	s.Resumed()
	s.Resumed() // nothing open: nothing to forget
	if _, _, gaps, _ := s.Find(Query{}); len(gaps) != 0 {
		t.Errorf("gaps after resuming: %+v", gaps)
	}
	if _, _, _, held, _ := s.Absent(context.Background(), Query{}, 20*time.Millisecond); !held {
		t.Error("a window after resuming did not hold")
	}
}

func TestAbsentDoesNotHoldAcrossAGap(t *testing.T) {
	s := New(10)
	_, cursor, _, _ := s.Find(Query{})
	go func() {
		time.Sleep(20 * time.Millisecond)
		s.Lost(time.Unix(100, 0))
	}()
	start := time.Now()
	got, _, gaps, held, err := s.Absent(context.Background(), Query{Since: cursor}, 5*time.Second)
	if err != nil || held || len(got) != 0 || len(gaps) != 1 {
		t.Fatalf("got %d events, gaps %+v, held %v, err %v; want no events, one gap, not held", len(got), gaps, held, err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the window was waited out although evic had stopped listening")
	}

	// A match still answers, and the gap comes with it.
	s.Recovered(time.Unix(103, 0))
	s.Add(event("A", `{}`), nil, nil)
	got, _, gaps, held, _ = s.Absent(context.Background(), Query{Since: cursor}, 5*time.Second)
	if len(got) != 1 || len(gaps) != 1 || held {
		t.Errorf("got %d events, gaps %+v, held %v; want the event and the gap", len(got), gaps, held)
	}
}

// The buffer counts events, and an event can be a megabyte that decodes
// to many more: the store also keeps to a size, the newest event first.
func TestTheStoreKeepsToASize(t *testing.T) {
	s := New(1000)
	s.limit = 1 << 20
	big := "[" + strings.Repeat("0,", 5_000) + "0]" // 10 kB, and far more decoded
	for range 40 {
		s.Add(event("Big", big), nil, nil)
	}
	if s.held > s.limit {
		t.Errorf("the store holds %d bytes, over its %d", s.held, s.limit)
	}
	if n := s.Len(); n < 1 || n >= 40 {
		t.Errorf("%d events held", n)
	}
	// One event over the size on its own is still kept.
	one := New(10)
	one.limit = 1 << 10
	one.Add(event("Small", `{}`), nil, nil)
	rec := one.Add(event("Huge", big), nil, nil)
	got, _, _, _ := one.Find(Query{})
	if len(got) != 1 || got[0].ID != rec.ID {
		t.Errorf("held %d events", len(got))
	}
}

// An event's size is all of it: one with a long type and no payload
// counts for what it holds.
func TestTheSizeCountsTheEnvelopeAndTheProblems(t *testing.T) {
	s := New(1000)
	s.limit = 1 << 20
	long := strings.Repeat("t", 100_000)
	for range 40 {
		s.Add(envelope.Event{Type: long, Source: long, Data: json.RawMessage("null")}, nil,
			[]contracts.Problem{{Path: long, Message: long}})
	}
	if n := s.Len(); n < 1 || n > 3 {
		t.Errorf("%d events of 400 kB held in a megabyte", n)
	}
	if rec := s.Add(envelope.Event{ID: "abc", Type: "T", Data: json.RawMessage("null")}, nil, nil); rec.Cost() < 4 {
		t.Errorf("an event costs %d", rec.Cost())
	}
}

// A question is answered from the events as they were when it was
// asked, without holding up what arrives meanwhile.
func TestFindDoesNotHoldTheStore(t *testing.T) {
	s := New(4)
	for range 4 {
		s.Add(event("A", `{"n":1}`), nil, nil)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 2000 {
			s.Add(event("A", `{"n":1}`), nil, nil)
		}
	}()
	for range 2000 {
		if got, _, _, _ := s.Find(Query{Where: where(t, "data.n:1")}); len(got) == 0 || len(got) > 4 {
			t.Fatalf("%d events", len(got))
		}
	}
	<-done
}
