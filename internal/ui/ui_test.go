package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/envelope"
	"github.com/hungovercoders/evic/internal/store"
)

var info = Info{Version: "1.2.3", URL: "http://127.0.0.1:4010", Adapter: "webhook", Source: "POST /v1/ingest"}

func record(id, kind, data string, valid *bool, problems ...contracts.Problem) store.Record {
	return store.Record{Event: envelope.Event{ID: id, Type: kind, Source: "payments-api", Time: "2026-12-07T10:00:0" + id[len(id)-1:] + "Z", Data: json.RawMessage(data)},
		Valid: valid, Errors: problems}
}

// three is a model that has heard a valid event, an invalid one and one
// no contract covers.
func three(t *testing.T, i Info) *Model {
	t.Helper()
	yes, no := true, false
	m := New(i)
	m.Resize(120, 20)
	m.Update(Heard{record("e-1", "PaymentSettled", `{"paymentId":"p-1","amount":25.5}`, &yes)})
	m.Update(Heard{record("e-2", "PaymentSettled", `{"paymentId":"p-2","amount":"25.50"}`, &no, contracts.Problem{Path: "data.amount", Message: "want a number"})})
	m.Update(Heard{record("e-3", "PaymentRefunded", `{"paymentId":"p-1","lines":[1,2,3,4,5,6,7,8,9]}`, nil)})
	return m
}

var escapes = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// screen is the frame without its colour, checked to be the size asked
// for.
func screen(t *testing.T, m *Model) string {
	t.Helper()
	frame := escapes.ReplaceAllString(m.View(), "")
	lines := strings.Split(frame, "\n")
	if len(lines) != m.height {
		t.Fatalf("the frame has %d lines on a terminal of %d", len(lines), m.height)
	}
	for i, line := range lines {
		if n := utf8.RuneCountInString(line); n > m.width {
			t.Fatalf("line %d is %d wide on a terminal of %d: %q", i, n, m.width, line)
		}
	}
	return frame
}

func has(t *testing.T, frame string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(frame, want) {
			t.Errorf("the screen lacks %q:\n%s", want, frame)
		}
	}
}

func TestListsEventsAndOpensTheNewest(t *testing.T) {
	m := three(t, info)
	has(t, screen(t, m),
		" evic 1.2.3  POST /v1/ingest → http://127.0.0.1:4010", "3 heard · 1 invalid  ● live",
		"✓ 10:00:01  PaymentSettled", "✗ 10:00:02  PaymentSettled", "·>10:00:03  PaymentRefunded",
		"│ PaymentRefunded", "id      e-3", "source  payments-api", "valid   no contract covers this type",
		`"paymentId": "p-1",`, "↓ more (tab, then ↓)", "q quit")
}

func TestMovingStopsFollowingAndTheEndResumesIt(t *testing.T) {
	m := three(t, info)
	m.Press("k")
	has(t, screen(t, m), "‖ paused", "✗>10:00:02", "valid   ✗ breaks its contract", "data.amount: want a number",
		"curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'")
	// A new event arrives and the cursor stays where it was put.
	m.Update(Heard{record("e-4", "PaymentFailed", `{}`, nil)})
	has(t, screen(t, m), "4 heard", "✗>10:00:02", "· 10:00:04  PaymentFailed")
	m.Press("G")
	has(t, screen(t, m), "● live", "·>10:00:04  PaymentFailed")
	m.Press("g")
	has(t, screen(t, m), "✓>10:00:01", "valid   ✓ matches its contract")
	m.Press("f")
	has(t, screen(t, m), "● live", "·>10:00:04")
	m.Press("up down pgup pgdown home end x")
	has(t, screen(t, m), "·>10:00:04")
}

func TestFilters(t *testing.T) {
	m := three(t, info)
	m.Press("/")
	m.Type("refundx")
	m.Press("backspace")
	has(t, screen(t, m), " / refund▌", "enter apply")
	m.Press("enter")
	has(t, screen(t, m), "showing 1 of 3 · text refund · esc clears", "·>10:00:03  PaymentRefunded")
	if strings.Contains(screen(t, m), "PaymentSettled  ") {
		t.Error("the filter let another type through")
	}

	// Text with a colon in it is a where condition.
	m.Press("/ ctrl+u")
	m.Type("data.paymentId:p-1")
	m.Press("enter")
	has(t, screen(t, m), "showing 2 of 3 · where data.paymentId:p-1", "✓ 10:00:01", "·>10:00:03")
	m.Press("esc")
	has(t, screen(t, m), "✗ 10:00:02")

	m.Press("i")
	has(t, screen(t, m), "showing 1 of 3 · invalid only", "✗>10:00:02")
	m.Press("/")
	m.Type("nothing")
	m.Press("enter")
	has(t, screen(t, m), "No event passes the filter. esc clears it.")
	// esc while typing leaves the filter as it was.
	m.Press("/")
	m.Type("more")
	m.Press("esc esc")
	has(t, screen(t, m), "✓ 10:00:01", "↑↓ move")
}

func TestTheDetailScrolls(t *testing.T) {
	m := three(t, info)
	m.Press("tab")
	has(t, screen(t, m), "↑↓ scroll · tab back to the list")
	m.Press("j j j")
	has(t, screen(t, m), "↑ more")
	m.Press("G")
	has(t, screen(t, m), "ask evic for it:", "curl 'http://127.0.0.1:4010/v1/events?type=PaymentRefunded'")
	m.Press("g esc k")
	has(t, screen(t, m), "✗>10:00:02", "↑↓ move")
}

func TestNarrowAndEmptyScreens(t *testing.T) {
	m := three(t, info)
	m.Resize(60, 24)
	has(t, screen(t, m), "·>10:00:03  PaymentRefunded", "id      e-3")
	m.Resize(10, 3) // smaller than the UI will draw: it holds to its least
	screen(t, m)

	empty := New(info)
	empty.Resize(100, 12)
	has(t, screen(t, empty), "Nothing heard yet. Deliver an event:", "curl -s http://127.0.0.1:4010/v1/ingest -d @event.json", "0 heard")
	bus := New(Info{Adapter: "kafka", Source: "Kafka payments", URL: "http://x"})
	bus.Update(Skipped{Err: errors.New("not JSON")})
	has(t, screen(t, bus), "Nothing heard yet. Listening on Kafka payments.", "1 unreadable")
	bus.Update(Away{})
	has(t, screen(t, bus), "◌ reconnecting")
	bus.Update(Back{Missed: true})
	bus.Update(Away{})
	bus.Update(Back{}) // it took up where it stopped: nothing missed
	has(t, screen(t, bus), "1 unreadable · 1 gap", "● live")
}

func TestKeepsOnlyTheNewestEvents(t *testing.T) {
	m := New(Info{Limit: 2})
	m.Resize(120, 12)
	for _, id := range []string{"e-1", "e-2", "e-3"} {
		m.Update(Heard{record(id, "Tick", `{}`, nil)})
	}
	frame := screen(t, m)
	has(t, frame, "3 heard", "e-2", "e-3")
	if strings.Contains(frame, "e-1") {
		t.Errorf("the oldest event is still listed:\n%s", frame)
	}
}

func TestColourChangesNothingButTheColour(t *testing.T) {
	plain, coloured := three(t, info), three(t, Info{Version: info.Version, URL: info.URL, Adapter: info.Adapter, Source: info.Source, Colour: true})
	if strings.Contains(plain.View(), "\x1b") {
		t.Error("a model without colour drew an escape sequence")
	}
	for _, want := range []string{chosen, green + "✓" + reset, red + "✗" + reset, blue + `"paymentId"` + reset} {
		if !strings.Contains(coloured.View(), want) {
			t.Errorf("the coloured screen lacks %q", want)
		}
	}
	// The cursor is a marker without colour and a highlighted line with it.
	if got, want := strings.ReplaceAll(screen(t, plain), "·>", "· "), screen(t, coloured); got != want {
		t.Errorf("without its colour the screen is\n%s\nwant\n%s", want, got)
	}
}

func TestDecodesKeys(t *testing.T) {
	for in, want := range map[string]string{
		"j": "j", "é": "é", "\r": "enter", "\t": "tab", "\x7f": "backspace", "\x03": "ctrl+c", "\x15": "ctrl+u",
		"\x1b[A": "up", "\x1bOB": "down", "\x1b[H": "home", "\x1b[F": "end", "\x1b[1~": "home", "\x1b[4~": "end",
		"\x1b[5~": "pgup", "\x1b[6~": "pgdown", "\x1b\x1b": "esc",
	} {
		k, used, ok := decodeKey([]byte(in))
		if !ok || k.String() != want || used == 0 {
			t.Errorf("%q decoded as %q (%d bytes, ok %v), want %q", in, k, used, ok, want)
		}
		if want != "é" && ParseKey(want) != k {
			t.Errorf("ParseKey(%q) is not the key %q decodes to", want, in)
		}
	}
	for name, in := range map[string]string{"alt and a key": "\x1bx", "a mouse report": "\x1b[<0;1;1M", "a control character": "\x01", "bad UTF-8": "\xff\xff\xff\xff"} {
		if _, used, ok := decodeKey([]byte(in)); ok || used == 0 {
			t.Errorf("%s was taken as a key", name)
		}
	}
	for name, in := range map[string]string{"nothing": "", "a lone escape": "\x1b", "half a sequence": "\x1b[", "half a rune": "\xc3"} {
		if _, used, _ := decodeKey([]byte(in)); used != 0 {
			t.Errorf("%s consumed %d bytes", name, used)
		}
	}
}

// output collects what the program writes, safely.
type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

// The loop draws events as they arrive and keys as they are pressed,
// takes a lone ESC for the escape key, and ends on q.
func TestLoopDrawsEventsAndKeys(t *testing.T) {
	keys, typed := io.Pipe()
	out := &output{}
	msgs := make(chan Msg, 8)
	m := New(info)
	done := make(chan struct{})
	go func() {
		defer close(done)
		loop(context.Background(), m, keys, out, msgs, func() (int, int) { return 110, 16 })
	}()
	eventually(t, "the first frame", func() bool { return strings.Contains(out.String(), "Nothing heard yet") })
	if !strings.HasPrefix(out.String(), cursorHome) || !strings.Contains(out.String(), eraseLine+"\r\n") {
		t.Errorf("the frame is not painted over the last: %q", out.String()[:40])
	}
	for _, id := range []string{"e-1", "e-2"} {
		msgs <- Heard{record(id, "PaymentSettled", `{}`, nil)}
	}
	eventually(t, "the events are drawn", func() bool { return strings.Contains(out.String(), "2 heard") })
	_, _ = typed.Write([]byte("\x1b[A"))
	eventually(t, "the cursor moved", func() bool { return strings.Contains(out.String(), "‖ paused") })
	_, _ = typed.Write([]byte("/x\x1b"))
	eventually(t, "the filter opened", func() bool { return strings.Contains(out.String(), "/ x▌") })
	eventually(t, "a lone escape closed it", func() bool {
		return strings.HasSuffix(strings.TrimRight(escapes.ReplaceAllString(out.String(), ""), " \x1b[JK"), "q quit")
	})
	_, _ = typed.Write([]byte("q"))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("q did not end the loop")
	}

	// A context that ends, ends it too.
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() {
		defer close(done)
		loop(ctx, New(info), keys, io.Discard, msgs, func() (int, int) { return 80, 24 })
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the context did not end the loop")
	}
}

// An event's own text cannot move the cursor, clear the screen or add a
// line: the frame is as tall as the terminal whatever was heard.
func TestAnEventsTextCannotDriveTheTerminal(t *testing.T) {
	m := New(Info{URL: "http://127.0.0.1:4010"})
	no := false
	rec := record("a\rb\nevic: forged", "x\x1b]52;c;aGk=\x07\x1b[2J", `not json \x1b[2J`, &no,
		contracts.Problem{Path: "data\x1b[31m", Message: "bad\u009b0m"})
	rec.Source = "s\u202ecrs"
	rec.Data = []byte("raw\x1b[2J\nsecond")
	m.Update(Heard{Record: rec})
	frame := m.View()
	for _, r := range frame {
		if r == '\x1b' || r == '\r' || r == '\a' || r == '\u009b' || r == '\u202e' {
			t.Fatalf("the frame holds %q:\n%q", r, frame)
		}
	}
	if got := strings.Count(frame, "\n") + 1; got != 24 {
		t.Errorf("the frame is %d lines, want 24", got)
	}
}

// The rows are a second copy of what the store holds, so they keep to
// its size as well as to a count; the newest event always stays.
func TestTheRowsKeepToASize(t *testing.T) {
	st := store.New(1000)
	big := json.RawMessage("[" + strings.Repeat("0,", 5_000) + "0]")
	m := New(Info{})
	m.budget = 1 << 20
	for range 40 {
		m.Update(Heard{st.Add(envelope.Event{Type: "Big", Data: big}, nil, nil)})
	}
	if m.held > m.budget || m.held != weight(m.rows) {
		t.Errorf("the rows hold %d bytes of %d, and weigh %d", m.held, m.budget, weight(m.rows))
	}
	if n := len(m.rows); n < 1 || n >= 40 {
		t.Errorf("%d rows held", n)
	}
	m.budget = 1
	m.Update(Heard{st.Add(envelope.Event{ID: "last", Type: "Big", Data: big}, nil, nil)})
	if len(m.rows) != 1 || m.rows[0].rec.ID != "last" {
		t.Errorf("%d rows held", len(m.rows))
	}
}
