// Command shot regenerates the terminal recording in website/public/assets
// from real evic output: it runs evic serve in-process, delivers an event
// and asks about it over HTTP, and renders what the terminal showed as an
// animated SVG, with a poster of its last frame. Run it with `task shots`
// after changing anything evic prints or answers.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/hungovercoders/evic/internal/cli"
)

// addr is where the recording shows evic listening. It has to be free on
// the machine generating it; the address in the picture is part of the
// picture.
const addr = "127.0.0.1:4010"

// The event the recording delivers: valid against examples/payments.
const settled = `{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1","amount":25.5,"currency":"GBP"}}`

func main() {
	out := flag.String("out", "website/public/assets", "directory to write the SVGs into")
	contracts := flag.String("contracts", "examples/payments/asyncapi", "the contracts evic validates against in the recording")
	flag.Parse()
	if err := generate(*out, *contracts); err != nil {
		log.Fatalf("shot: %v", err)
	}
}

func generate(dir, contracts string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // the docs assets directory the caller named
		return err
	}
	frames, err := demo(contracts)
	if err != nil {
		return err
	}
	const title = "evic serve"
	path := filepath.Join(dir, "evic-demo.svg")
	// The poster is the last frame on its own: what the pages show in place
	// of the animation under prefers-reduced-motion
	// (website/plugins/rehype-recordings.mjs, and the README's <picture>).
	for file, content := range map[string]string{
		path: AnimatedSVG(title, frames),
		strings.TrimSuffix(path, ".svg") + "-poster.svg": AnimatedSVG(title, frames[len(frames)-1:]),
	} {
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil { //nolint:gosec // a committed docs asset
			return err
		}
		fmt.Println("wrote", file)
	}
	return nil
}

// buffer is evic's stderr, written by evic while the recording reads it.
type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

// take returns what has been written since the last call, waiting a
// moment for the first of it: evic logs an event after it has answered
// the request that delivered it.
func (b *buffer) take() string {
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		b.mu.Lock()
		if b.b.Len() > 0 || time.Now().After(deadline) {
			defer b.mu.Unlock()
			defer b.b.Reset()
			return b.b.String()
		}
		b.mu.Unlock()
	}
}

// SGR sequences for what the recording colours itself: the prompt, the
// log line among a command's output, and JSON the way jq colours it. The
// words are all as evic and its API wrote them.
const (
	prompt = "\x1b[1;38;5;212m$\x1b[0m "
	dim    = "\x1b[2m"
	reset  = "\x1b[0m"
	key    = "\x1b[38;5;39m"
	text   = "\x1b[38;5;114m"
	value  = "\x1b[38;5;215m"
)

// A line of indented JSON: its key, if it has one, and a scalar value.
var jsonLine = regexp.MustCompile(`^(\s*)("[^"]*")?(: )?("(?:[^"\\]|\\.)*"|true|false|null|-?[0-9.eE+-]+)?(.*)$`)

// colour paints indented JSON as jq does: keys, strings, and the rest.
func colour(pretty string) string {
	lines := strings.Split(pretty, "\n")
	for i, line := range lines {
		m := jsonLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		k, v := m[2], m[4]
		if k != "" && m[3] == "" { // a string in an array, not a key
			k, v = "", k
		}
		out := m[1]
		if k != "" {
			out += key + k + reset + m[3]
		}
		switch {
		case strings.HasPrefix(v, `"`):
			out += text + v + reset
		case v != "":
			out += value + v + reset
		}
		lines[i] = out + m[5]
	}
	return strings.Join(lines, "\n")
}

// screen is the terminal as the recording builds it up.
type screen struct {
	lines  []string
	frames []Frame
}

// run shows a command being typed, then what it printed.
func (s *screen) run(caption, command, output string) {
	s.lines = append(s.lines, prompt+command)
	s.frames = append(s.frames, Frame{Text: s.text(), Hold: 1500 * time.Millisecond, Caption: caption})
	s.lines = append(s.lines, strings.Split(strings.TrimRight(output, "\n"), "\n")...)
	s.frames = append(s.frames, Frame{Text: s.text(), Hold: 3500 * time.Millisecond, Caption: caption})
}

func (s *screen) clear() { s.lines = nil }

func (s *screen) text() string { return strings.Join(s.lines, "\n") }

// demo is the recording: evic started, an event delivered, and the two
// questions a test asks. Every line of output is what evic wrote or
// answered when this ran.
func demo(contracts string) ([]Frame, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logs := &buffer{}
	app := cli.New()
	app.Stdout, app.Stderr, app.Context = io.Discard, logs, ctx
	listening := make(chan struct{})
	app.Listening = func(string) { close(listening) }
	done := make(chan int, 1)
	go func() { done <- app.Run([]string{"serve", "--addr", addr, "--contracts", contracts}) }()
	select {
	case <-listening:
	case code := <-done:
		return nil, fmt.Errorf("evic serve exited %d: %s", code, logs.take())
	case <-time.After(10 * time.Second):
		return nil, errors.New("evic serve never listened")
	}

	base := "http://" + addr
	s := &screen{}
	s.run("1 · evic listens", "evic serve --contracts ./asyncapi &", logs.take())

	accepted, err := call(http.MethodPost, base+"/v1/ingest", settled)
	if err != nil {
		return nil, err
	}
	s.run("2 · your service publishes an event",
		"curl -s localhost:4010/v1/ingest -H 'Content-Type: application/cloudevents+json' -d @settled.json",
		accepted+"\n"+dim+strings.TrimRight(logs.take(), "\n")+reset)

	s.clear()
	const asked = "/v1/events?type=PaymentSettled&where=data.paymentId:p-1"
	events, err := call(http.MethodGet, base+asked, "")
	if err != nil {
		return nil, err
	}
	s.run("3 · a test asks: was it published?", "curl -s 'localhost:4010"+asked+"' | jq", pretty(events))

	const quiet = "/v1/events?type=PaymentFailed&absent=2s"
	absent, err := call(http.MethodGet, base+quiet, "")
	if err != nil {
		return nil, err
	}
	var body struct{ Absent json.RawMessage }
	if err := json.Unmarshal([]byte(absent), &body); err != nil || body.Absent == nil {
		return nil, fmt.Errorf("the absent answer has no absent in it: %s", absent)
	}
	s.run("4 · and: did nothing go wrong?", "curl -s 'localhost:4010"+quiet+"' | jq .absent", pretty(string(body.Absent)))
	s.frames[len(s.frames)-1].Hold = 5 * time.Second
	return s.frames, nil
}

// call makes one request to evic and returns the body it answered with.
func call(method, url, body string) (string, error) {
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/cloudevents+json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("%s %s: %s: %s", method, url, resp.Status, raw)
	}
	return strings.TrimSpace(string(raw)), nil
}

// pretty indents JSON the way jq prints it.
func pretty(raw string) string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(raw), "", "  "); err != nil {
		return raw
	}
	return colour(out.String())
}
