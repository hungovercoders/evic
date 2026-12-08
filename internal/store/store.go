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

// ErrCursor reports a cursor this store did not hand out.
var ErrCursor = errors.New("not a cursor from this evic run: take one from the cursor field of a response")

// Store holds the most recent events, up to its capacity. It is safe for
// concurrent use.
type Store struct {
	capacity int
	epoch    string

	mu      sync.Mutex
	records []Record
	last    uint64
	changed chan struct{} // closed and replaced on every Add
}

// New returns a store that keeps the latest capacity events.
func New(capacity int) *Store {
	if capacity < 1 {
		capacity = 1
	}
	return &Store{
		capacity: capacity,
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
	if ev.ID == "" {
		ev.ID = "evic-" + strconv.FormatUint(s.last, 10)
	}
	if problems == nil {
		problems = []contracts.Problem{}
	}
	rec := Record{
		Event: ev, Valid: valid, Errors: problems, seq: s.last,
		subject: filter.Subject{ID: ev.ID, Type: ev.Type, Source: ev.Source, Time: ev.Time, Data: data},
	}
	s.records = append(s.records, rec)
	if over := len(s.records) - s.capacity; over > 0 {
		s.records = append(s.records[:0:0], s.records[over:]...)
	}
	close(s.changed)
	s.changed = make(chan struct{})
	return rec
}

// Len is how many events the store holds.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

// Find returns the matching events, oldest first, and the cursor that
// excludes everything heard so far.
func (s *Store) Find(q Query) ([]Record, string, error) {
	since, err := s.parseCursor(q.Since)
	if err != nil {
		return nil, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.match(q, since), s.cursor(), nil
}

// Absent watches for a matching event for the length of the window. It
// returns as soon as one is heard, an event already held included, with
// held false; held is true when the window passed without one.
func (s *Store) Absent(ctx context.Context, q Query, window time.Duration) (events []Record, cursor string, held bool, err error) {
	since, err := s.parseCursor(q.Since)
	if err != nil {
		return nil, "", false, err
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	for {
		s.mu.Lock()
		events, cursor = s.match(q, since), s.cursor()
		changed := s.changed
		s.mu.Unlock()
		if len(events) > 0 {
			return events, cursor, false, nil
		}
		select {
		case <-changed:
		case <-timer.C:
			return events, cursor, true, nil
		case <-ctx.Done():
			return events, cursor, false, ctx.Err()
		}
	}
}

func (s *Store) match(q Query, since uint64) []Record {
	out := []Record{}
	for _, rec := range s.records {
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
