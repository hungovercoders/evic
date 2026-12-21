// Package store is evic's memory: the events heard so far, in order, with
// the queries the HTTP API asks of them.
package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/envelope"
	"github.com/hungovercoders/evic/internal/filter"
)

// Record is an event as the store keeps it.
type Record struct {
	envelope.Event
	// Valid is nil when no contract covers the event's type.
	Valid  *bool
	Errors []contracts.Problem

	seq     uint64
	subject filter.Subject
	cost    int // what holding it costs, in bytes, near enough
}

// Query selects events: every condition must hold.
type Query struct {
	Type  string
	Where []filter.Cond
	// Since is a cursor from an earlier response; empty or Start means
	// everything still held.
	Since string
}

// Start is the cursor that excludes nothing: the same as giving none. It
// lets a file default its cursor variable to something sendable.
const Start = "start"

// MaxBytes is the most memory the events held may take, by the store's
// own estimate. The capacity counts events, and an event can be a
// megabyte: without this the two multiply. The newest event is kept
// whatever it costs.
const MaxBytes = 256 << 20

// ErrCursor reports a cursor this store did not hand out.
var ErrCursor = errors.New("not a cursor from this evic run: take one from the cursor field of a response")

// Store holds the most recent events, up to its capacity. It is safe for
// concurrent use.
type Store struct {
	capacity int
	limit    int // MaxBytes, but for a test
	epoch    string

	mu      sync.Mutex
	records []Record
	held    int // the cost of records
	last    uint64
	named   uint64 // how many events have been heard: evic-<n> for one with no id
	gaps    []gap
	changed chan struct{} // closed and replaced on every Add, Lost and Recovered
}

// Gap is a stretch evic was not listening: its connection to the bus had
// ended and it was reconnecting. What was published in it was not heard.
type Gap struct {
	// From is when evic noticed the connection had ended.
	From time.Time
	// To is when it was listening again; zero while it is still away.
	To time.Time
}

// gap is a Gap and where it fell among the events: after the one
// numbered after.
type gap struct {
	Gap
	after uint64
}

// New returns a store that keeps the latest capacity events.
func New(capacity int) *Store {
	if capacity < 1 {
		capacity = 1
	}
	return &Store{
		capacity: capacity,
		limit:    MaxBytes,
		epoch:    newEpoch(),
		changed:  make(chan struct{}),
	}
}

// Add appends an event, giving it an id when its envelope had none.
func (s *Store) Add(ev envelope.Event, valid *bool, problems []contracts.Problem) Record {
	var data any
	dec := json.NewDecoder(bytes.NewReader(ev.Data))
	dec.UseNumber()
	_ = dec.Decode(&data) // a payload that is not JSON has nothing to filter on

	s.mu.Lock()
	defer s.mu.Unlock()
	s.last++
	s.named++
	if ev.ID == "" {
		ev.ID = "evic-" + strconv.FormatUint(s.named, 10)
	}
	if problems == nil {
		problems = []contracts.Problem{}
	}
	rec := Record{
		Event: ev, Valid: valid, Errors: problems, seq: s.last,
		subject: filter.Subject{ID: ev.ID, Type: ev.Type, Source: ev.Source, Time: ev.Time, Data: data},
		cost:    len(ev.ID) + len(ev.Type) + len(ev.Source) + len(ev.Time) + len(ev.Data) + weigh(data) + said(problems),
	}
	s.records = append(s.records, rec)
	s.held += rec.cost
	over := max(len(s.records)-s.capacity, 0)
	for over < len(s.records)-1 && s.held-s.spent(over) > s.limit {
		over++
	}
	if over > 0 {
		s.held -= s.spent(over)
		// A new slice, so a Find reading the old one is not disturbed.
		s.records = append(s.records[:0:0], s.records[over:]...)
	}
	s.wake()
	return rec
}

// Cost estimates what the record takes to hold, in bytes: the envelope's
// fields, the payload as it arrived and as it was decoded, and what its
// contract said of it.
func (r Record) Cost() int { return r.cost }

// said is the length of what a contract said of an event.
func said(problems []contracts.Problem) int {
	total := 0
	for _, p := range problems {
		total += len(p.Path) + len(p.Message)
	}
	return total
}

// spent is the cost of the oldest n events.
func (s *Store) spent(n int) int {
	total := 0
	for _, rec := range s.records[:n] {
		total += rec.cost
	}
	return total
}

// weigh estimates what a decoded payload costs to hold, in bytes: a
// short JSON array of small numbers decodes to many times its length.
func weigh(v any) int {
	const node = 48 // an interface, a header and a small allocation
	switch v := v.(type) {
	case map[string]any:
		total := node
		for k, e := range v {
			total += node + len(k) + weigh(e)
		}
		return total
	case []any:
		total := node
		for _, e := range v {
			total += weigh(e)
		}
		return total
	case string:
		return node + len(v)
	case json.Number:
		return node + len(v)
	}
	return node
}

// Len is how many events the store holds.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

// Lost opens a gap: evic has stopped listening and is trying to again.
func (s *Store) Lost(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.away() {
		return
	}
	s.gaps = append(s.gaps, gap{Gap: Gap{From: at}, after: s.last})
	s.wake()
}

// Recovered closes the open gap: evic is listening again, and missed
// whatever was published since Lost. A cursor taken from now on is past
// the gap, so the sequence moves on even though no event arrived.
func (s *Store) Recovered(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.away() {
		return
	}
	s.gaps[len(s.gaps)-1].To = at
	s.last++
	s.wake()
}

// Resumed forgets the open gap: evic is listening again from where it
// stopped, so nothing was missed.
func (s *Store) Resumed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.away() {
		return
	}
	s.gaps = s.gaps[:len(s.gaps)-1]
	s.wake()
}

// away reports whether a gap is open.
func (s *Store) away() bool {
	return len(s.gaps) > 0 && s.gaps[len(s.gaps)-1].To.IsZero()
}

func (s *Store) wake() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// missed is the gaps a question asked since a cursor covers: those that
// began at or after it, the open one included.
func (s *Store) missed(since uint64) []Gap {
	var out []Gap
	for _, g := range s.gaps {
		if g.after >= since {
			out = append(out, g.Gap)
		}
	}
	return out
}

// Find returns the matching events, oldest first, the cursor that
// excludes everything heard so far, and the gaps the question covers.
func (s *Store) Find(q Query) ([]Record, string, []Gap, error) {
	since, err := s.parseCursor(q.Since)
	if err != nil {
		return nil, "", nil, err
	}
	// Matching happens outside the lock, on the events as they were:
	// they do not change once added, and a slow question must not hold
	// up /v1/health or the next event.
	s.mu.Lock()
	records, cursor, gaps := s.records, s.cursor(), s.missed(since)
	s.mu.Unlock()
	return match(records, q, since), cursor, gaps, nil
}

// Absent watches for a matching event for the length of the window. It
// returns as soon as one is heard, an event already held included, with
// held false; held is true when the window passed without one. It also
// returns, with held false, as soon as the question covers a gap: evic
// cannot say nothing was published while it was not listening.
func (s *Store) Absent(ctx context.Context, q Query, window time.Duration) (events []Record, cursor string, gaps []Gap, held bool, err error) {
	since, err := s.parseCursor(q.Since)
	if err != nil {
		return nil, "", nil, false, err
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	for {
		s.mu.Lock()
		records, changed := s.records, s.changed
		cursor, gaps = s.cursor(), s.missed(since)
		s.mu.Unlock()
		events = match(records, q, since)
		if len(events) > 0 || len(gaps) > 0 {
			return events, cursor, gaps, false, nil
		}
		select {
		case <-changed:
		case <-timer.C:
			return events, cursor, nil, true, nil
		case <-ctx.Done():
			return events, cursor, nil, false, ctx.Err()
		}
	}
}

func match(records []Record, q Query, since uint64) []Record {
	out := []Record{}
	for _, rec := range records {
		if rec.seq <= since || (q.Type != "" && rec.Type != q.Type) {
			continue
		}
		ok := true
		for _, c := range q.Where {
			if !c.Match(rec.subject) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, rec)
		}
	}
	return out
}

// newEpoch names one run of a store: the time it began, and random
// bits beside it because a coarse clock (Windows) can give two stores
// the same reading.
func newEpoch() string {
	var salt [4]byte
	_, _ = rand.Read(salt[:]) // crypto/rand does not fail
	return strconv.FormatInt(time.Now().UnixNano(), 36) + strconv.FormatUint(uint64(binary.BigEndian.Uint32(salt[:])), 36)
}

// A cursor is the run's epoch and the last sequence number, so one from
// an earlier run is recognised rather than silently hiding every event.
func (s *Store) cursor() string {
	return s.epoch + "." + strconv.FormatUint(s.last, 10)
}

func (s *Store) parseCursor(c string) (uint64, error) {
	if c == "" || c == Start {
		return 0, nil
	}
	epoch, seq, ok := strings.Cut(c, ".")
	n, err := strconv.ParseUint(seq, 10, 64)
	if !ok || epoch != s.epoch || err != nil {
		return 0, ErrCursor
	}
	return n, nil
}
