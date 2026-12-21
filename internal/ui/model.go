// Package ui is evic's terminal UI: the events evic hears, listed as
// they arrive, with the one under the cursor opened beside them. It
// has its own small terminal layer rather than a framework's: a model
// that takes messages and draws a frame (Update and View), and a
// program that feeds it keys and events on a real terminal (Run).
package ui

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/hungovercoders/evic/internal/filter"
	"github.com/hungovercoders/evic/internal/store"
)

// Info is what the UI says about the evic it is the face of.
type Info struct {
	Version string
	// URL is where the HTTP API is served.
	URL string
	// Adapter is the adapter's name, and Source where its events come
	// from, in words: "Kafka payments", "POST /v1/ingest".
	Adapter, Source string
	// Contracts are the event types a contract covers.
	Contracts []string
	// Limit is how many events the UI keeps; the oldest go first.
	Limit int
	// Colour is whether to draw in colour.
	Colour bool
}

// Msg is something that happened: a Key, a Heard event, a Skipped
// message, the connection going Away and coming Back, or the terminal's
// size.
type Msg any

// Heard is an event evic caught.
type Heard struct{ Record store.Record }

// Skipped is a message evic could not read as an event.
type Skipped struct{ Err error }

// Away says the connection to the bus ended and evic is reconnecting;
// Back says it is listening again, and whether it missed what was
// published meanwhile.
type (
	Away struct{}
	Back struct{ Missed bool }
)

type sizeMsg struct{ width, height int }

// row is one event as the UI holds it.
type row struct {
	rec     store.Record
	subject filter.Subject
	n       int // its place in everything heard, from 1
}

const (
	focusList = iota
	focusDetail
)

// Model is the UI's state. It is driven by Update and drawn by View,
// with no terminal involved: tests and the docs' screenshot use it as
// the program does.
type Model struct {
	info          Info
	rows          []row
	held          int   // what the rows' records cost to hold
	budget        int   // the most held may be: store.MaxBytes, but for a test
	shown         []int // the rows the filter lets through, as indices
	cursor        int   // into shown
	top           int   // the first of shown on screen
	follow        bool  // the cursor stays on the newest event
	focus         int
	detailTop     int
	width, height int

	typing      bool   // the filter is being edited
	draft       string // what has been typed
	query       string // the filter in force
	cond        *filter.Cond
	invalidOnly bool

	heard, invalid, skipped int
	away                    bool // reconnecting
	gaps                    int  // stretches in which events were missed
}

// New is a model with nothing heard yet.
func New(info Info) *Model {
	if info.Limit < 1 {
		info.Limit = 1000
	}
	return &Model{info: info, budget: store.MaxBytes, follow: true, width: 80, height: 24}
}

// Update takes one message and reports whether the UI should end.
func (m *Model) Update(msg Msg) (quit bool) {
	switch msg := msg.(type) {
	case sizeMsg:
		m.width, m.height = max(msg.width, 20), max(msg.height, 8)
	case Heard:
		m.add(msg.Record)
	case Skipped:
		m.skipped++
	case Away:
		m.away = true
	case Back:
		m.away = false
		if msg.Missed {
			m.gaps++
		}
	case Key:
		if m.typing {
			m.edit(msg)
			return false
		}
		return m.press(msg)
	}
	return false
}

func (m *Model) add(rec store.Record) {
	m.heard++
	if rec.Valid != nil && !*rec.Valid {
		m.invalid++
	}
	var data any
	dec := json.NewDecoder(bytes.NewReader(rec.Data))
	dec.UseNumber()
	_ = dec.Decode(&data)
	selected := m.selected()
	m.rows = append(m.rows, row{rec: rec, n: m.heard,
		subject: filter.Subject{ID: rec.ID, Type: rec.Type, Source: rec.Source, Time: rec.Time, Data: data}})
	m.held += rec.Cost()
	// The oldest go once there are too many, or once they weigh more
	// than the store itself would keep; the newest always stays.
	drop := max(len(m.rows)-m.info.Limit, 0)
	for drop < len(m.rows)-1 && m.held-weight(m.rows[:drop]) > m.budget {
		drop++
	}
	if drop > 0 {
		m.held -= weight(m.rows[:drop])
		m.rows = append(m.rows[:0:0], m.rows[drop:]...)
	}
	m.refilter(selected)
}

// selected is the place in everything heard of the event under the
// cursor; 0 when there is none.
func (m *Model) selected() int {
	if m.cursor < len(m.shown) {
		return m.rows[m.shown[m.cursor]].n
	}
	return 0
}

// refilter works out which rows show, and puts the cursor back on the
// event it was on, or on the newest when following.
func (m *Model) refilter(selected int) {
	m.shown = m.shown[:0]
	at := -1
	for i, r := range m.rows {
		if !m.passes(r) {
			continue
		}
		if r.n <= selected {
			at = len(m.shown)
		}
		m.shown = append(m.shown, i)
	}
	switch {
	case m.follow || at >= len(m.shown):
		m.cursor = max(len(m.shown)-1, 0)
	case at < 0:
		m.cursor = 0
	default:
		m.cursor = at
	}
}

// passes says whether the filter lets an event through: a where
// condition when the filter reads as one, and otherwise text that its
// type, source or ID holds.
func (m *Model) passes(r row) bool {
	if m.invalidOnly && (r.rec.Valid == nil || *r.rec.Valid) {
		return false
	}
	if m.cond != nil {
		return m.cond.Match(r.subject)
	}
	if m.query == "" {
		return true
	}
	q := strings.ToLower(m.query)
	return strings.Contains(strings.ToLower(r.rec.Type), q) || strings.Contains(strings.ToLower(r.rec.Source), q) ||
		strings.Contains(strings.ToLower(r.rec.ID), q)
}

// edit takes a key while the filter is being typed.
func (m *Model) edit(k Key) {
	switch k.Type {
	case KeyRune:
		m.draft += string(k.Rune)
	case KeyBackspace:
		if r := []rune(m.draft); len(r) > 0 {
			m.draft = string(r[:len(r)-1])
		}
	case KeyCtrlU:
		m.draft = ""
	case KeyEsc, KeyCtrlC:
		m.typing = false
	case KeyEnter:
		m.typing = false
		m.setQuery(strings.TrimSpace(m.draft))
	}
}

func (m *Model) setQuery(q string) {
	selected := m.selected()
	m.query, m.cond = q, nil
	if strings.Contains(q, ":") {
		if c, err := filter.Parse(q); err == nil {
			m.cond = &c
		}
	}
	m.refilter(selected)
	m.detailTop = 0
}

// press takes a key outside the filter and reports whether to quit.
func (m *Model) press(k Key) bool {
	switch k.String() {
	case "q", "ctrl+c":
		return true
	case "/":
		m.typing, m.draft = true, m.query
	case "esc":
		if m.focus == focusDetail {
			m.focus = focusList
		} else if m.query != "" || m.invalidOnly {
			m.invalidOnly = false
			m.setQuery("")
		}
	case "i":
		m.invalidOnly = !m.invalidOnly
		m.setQuery(m.query)
	case "f":
		m.follow = !m.follow
		m.refilter(m.selected())
	case "tab", "enter":
		m.focus = 1 - m.focus
	default:
		m.move(k)
	}
	return false
}

// steps is how far each key moves; page is filled in when it is used.
var steps = map[string]int{"up": -1, "k": -1, "down": 1, "j": 1}

// move takes the keys that move: the cursor in the list, or the text
// in the detail when that has the focus.
func (m *Model) move(k Key) {
	name := k.String()
	step, ok := steps[name]
	page := max(m.listHeight()-1, 1)
	switch name {
	case "pgup":
		step, ok = -page, true
	case "pgdown", " ":
		step, ok = page, true
	case "home", "g":
		step, ok = -len(m.rows)-m.detailTop, true
	case "end", "G":
		step, ok = len(m.rows)+1<<20, true
	}
	if !ok {
		return
	}
	if m.focus == focusDetail {
		m.detailTop = max(m.detailTop+step, 0) // View holds it to the text's length
		return
	}
	before := m.cursor
	m.cursor = min(max(m.cursor+step, 0), max(len(m.shown)-1, 0))
	// Reaching the newest event follows it; leaving it stops following.
	m.follow = m.cursor == len(m.shown)-1 && (step > 0 || m.follow && m.cursor == before)
	if m.cursor != before {
		m.detailTop = 0
	}
}

// weight is what the rows' records cost to hold.
func weight(rows []row) int {
	total := 0
	for _, r := range rows {
		total += r.rec.Cost()
	}
	return total
}
