// Command shot regenerates the terminal recording in website/public/assets
// from real evic output: it runs evic serve in-process, delivers events
// and asks about them over HTTP, then runs evic tail, and renders what the terminal showed as an
// animated SVG, with a poster of its last frame. Run it with `task shots`
// after changing anything evic prints or answers.
package main

import (
	"bytes"
	"context"
	"encoding/json"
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

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/cli"
	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/envelope"
	"github.com/hungovercoders/evic/internal/store"
	"github.com/hungovercoders/evic/internal/ui"
)

// addr is where the recording shows evic listening. It has to be free on
// the machine generating it; the address in the picture is part of the
// picture.
const addr = "127.0.0.1:4010"

// The events the recording delivers: one valid against
// examples/payments, one whose amount is not a number, and one no
// contract covers.
const (
	settled  = `{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1","amount":25.5,"currency":"GBP"}}`
	broken   = `{"specversion":"1.0","id":"e-2","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:05Z","data":{"paymentId":"p-2","amount":"25.50","currency":"GBP"}}`
	refunded = `{"specversion":"1.0","id":"e-3","type":"PaymentRefunded","source":"payments-api","time":"2026-12-07T10:00:09Z","data":{"paymentId":"p-1"}}`
)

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
	screens, err := interactive(contracts)
	if err != nil {
		return err
	}
	const title, uiTitle = "evic serve", "evic ui --contracts ./asyncapi"
	path, uiPath := filepath.Join(dir, "evic-demo.svg"), filepath.Join(dir, "evic-ui.svg")
	// The poster is the last frame on its own: what the pages show in place
	// of the animation under prefers-reduced-motion
	// (website/plugins/rehype-recordings.mjs, and the README's <picture>).
	for file, content := range map[string]string{
		path: AnimatedSVG(title, frames),
		strings.TrimSuffix(path, ".svg") + "-poster.svg": AnimatedSVG(title, frames[len(frames)-1:]),
		uiPath: AnimatedSVG(uiTitle, screens),
		strings.TrimSuffix(uiPath, ".svg") + "-poster.svg": AnimatedSVG(uiTitle, screens[len(screens)-1:]),
	} {
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil { //nolint:gosec // a committed docs asset
			return err
		}
		fmt.Println("wrote", file)
	}
	return nil
}

// interactive is evic ui watched for a few seconds: the empty screen,
// the recording's three events arriving, the cursor moved up to the one
// that breaks its contract, a filter typed and cleared, and the invalid
// events on their own. The events go through the envelope reader, the
// contracts and the store as they do when evic hears them, and the
// model that draws each frame is the one the terminal runs. The last
// frame, with the broken event opened, is the poster.
func interactive(dir string) ([]Frame, error) {
	set, err := contracts.Load(dir)
	if err != nil {
		return nil, err
	}
	m := ui.New(ui.Info{Version: cli.Version, URL: "http://" + addr, Adapter: "webhook", Source: "POST /v1/ingest", Colour: true})
	m.Resize(118, 24)
	var frames []Frame
	shot := func(caption string, hold time.Duration) {
		frames = append(frames, Frame{Text: m.View(), Hold: hold, Caption: caption})
	}
	shot("1 · evic ui listens", 2500*time.Millisecond)
	st := store.New(10)
	for _, event := range []string{settled, broken, refunded} {
		ev, err := envelope.Read(broker.Message{Body: []byte(event), Received: time.Now()})
		if err != nil {
			return nil, err
		}
		valid, problems := set.Validate(ev.Type, ev.Data)
		m.Update(ui.Heard{Record: st.Add(ev, valid, problems)})
		shot("2 · events arrive", 1800*time.Millisecond)
	}
	m.Press("/")
	for _, part := range []string{"Ref", "und", "ed"} {
		m.Type(part)
		shot("3 · / filters", 400*time.Millisecond)
	}
	m.Press("enter")
	shot("3 · / filters", 2500*time.Millisecond)
	m.Press("esc i")
	shot("4 · i shows what broke its contract", 3*time.Second)
	m.Press("i k")
	shot("5 · ↑ opens an event", 5*time.Second)
	return frames, nil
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

// evic is one evic command running in-process, with what it has written.
type evic struct {
	out, logs *buffer
	stop      func()
}

// start runs an evic command that listens, and returns once it does.
func start(args ...string) (*evic, error) {
	ctx, cancel := context.WithCancel(context.Background())
	e := &evic{out: &buffer{}, logs: &buffer{}}
	app := cli.New()
	app.Stdout, app.Stderr, app.Context, app.Colour = e.out, e.logs, ctx, true
	listening := make(chan struct{})
	app.Listening = func(string) { close(listening) }
	done := make(chan int, 1)
	go func() { done <- app.Run(args) }()
	e.stop = func() {
		cancel()
		<-done
	}
	select {
	case <-listening:
		return e, nil
	case code := <-done:
		cancel()
		return nil, fmt.Errorf("evic %s exited %d: %s", args[0], code, e.logs.take())
	case <-time.After(10 * time.Second):
		cancel()
		return nil, fmt.Errorf("evic %s never listened", args[0])
	}
}

// demo is the recording: evic started, events delivered, the two
// questions a test asks, and then evic tail watching events arrive.
// Every line of output is what evic wrote or answered when this ran.
func demo(contracts string) ([]Frame, error) {
	s := &screen{}
	serve, err := start("serve", "--addr", addr, "--contracts", contracts)
	if err != nil {
		return nil, err
	}
	err = asking(s, serve)
	serve.stop()
	if err != nil {
		return nil, err
	}
	tail, err := start("tail", "--addr", addr, "--contracts", contracts)
	if err != nil {
		return nil, err
	}
	defer tail.stop()
	if err := watching(s, tail); err != nil {
		return nil, err
	}
	s.frames[len(s.frames)-1].Hold = 5 * time.Second
	return s.frames, nil
}

// asking is the first half: evic serve, an event that fits its contract
// and one that does not, and the questions.
func asking(s *screen, serve *evic) error {
	base := "http://" + addr
	s.run("1 · evic listens", "evic serve --contracts ./asyncapi &", serve.logs.take())

	const deliver = "curl -s localhost:4010/v1/ingest -H 'Content-Type: application/cloudevents+json' -d @"
	accepted, err := call(http.MethodPost, base+"/v1/ingest", settled)
	if err != nil {
		return err
	}
	s.run("2 · your service publishes an event, and evic logs it", deliver+"settled.json", accepted+"\n"+serve.logs.take())
	if accepted, err = call(http.MethodPost, base+"/v1/ingest", broken); err != nil {
		return err
	}
	s.run("3 · one that breaks its contract is caught too", deliver+"broken.json", accepted+"\n"+serve.logs.take())

	s.clear()
	const asked = "/v1/events?type=PaymentSettled&where=data.paymentId:p-1"
	events, err := call(http.MethodGet, base+asked, "")
	if err != nil {
		return err
	}
	s.run("4 · a test asks: was it published?", "curl -s 'localhost:4010"+asked+"' | jq", pretty(events))

	const quiet = "/v1/events?type=PaymentFailed&absent=2s"
	absent, err := call(http.MethodGet, base+quiet, "")
	if err != nil {
		return err
	}
	var body struct{ Absent json.RawMessage }
	if err := json.Unmarshal([]byte(absent), &body); err != nil || body.Absent == nil {
		return fmt.Errorf("the absent answer has no absent in it: %s", absent)
	}
	s.run("5 · and: did nothing go wrong?", "curl -s 'localhost:4010"+quiet+"' | jq .absent", pretty(string(body.Absent)))
	return nil
}

// watching is the second half: evic tail printing each event as it
// arrives, through the jq filter the command line shows.
func watching(s *screen, tail *evic) error {
	const caption = "6 · or just watch them arrive: evic tail"
	s.clear()
	s.lines = append(s.lines, prompt+"evic tail --contracts ./asyncapi | jq -c '[.type, .data.paymentId, .valid]'", strings.TrimRight(tail.logs.take(), "\n"))
	s.frames = append(s.frames, Frame{Text: s.text(), Hold: 2 * time.Second, Caption: caption})
	for _, event := range []string{settled, broken, refunded} {
		if _, err := call(http.MethodPost, "http://"+addr+"/v1/ingest", event); err != nil {
			return err
		}
		var heard struct {
			Type  string `json:"type"`
			Valid *bool  `json:"valid"`
			Data  struct {
				PaymentID string `json:"paymentId"`
			} `json:"data"`
		}
		line := tail.out.take()
		if err := json.Unmarshal([]byte(line), &heard); err != nil {
			return fmt.Errorf("evic tail printed %q: %w", line, err)
		}
		picked, _ := json.Marshal([]any{heard.Type, heard.Data.PaymentID, heard.Valid})
		s.lines = append(s.lines, compact(string(picked)))
		s.frames = append(s.frames, Frame{Text: s.text(), Hold: 1500 * time.Millisecond, Caption: caption})
	}
	return nil
}

// compact colours one line of JSON values as jq -c does.
func compact(line string) string {
	return scalar.ReplaceAllStringFunc(line, func(v string) string {
		if strings.HasPrefix(v, `"`) {
			return text + v + reset
		}
		return value + v + reset
	})
}

// A JSON string, or a bare word or number.
var scalar = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|true|false|null|-?[0-9][0-9.eE+-]*`)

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
