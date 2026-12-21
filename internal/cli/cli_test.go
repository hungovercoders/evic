package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/envelope"
	"github.com/hungovercoders/evic/internal/store"
)

// safeBuffer is a buffer a command may write to while the test reads it.
type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errs safeBuffer
	a := New()
	a.Stdout, a.Stderr = &out, &errs
	code = a.Run(args)
	return code, out.String(), errs.String()
}

// start runs a listening command until the test ends and returns its
// base URL and its streams.
func start(t *testing.T, args ...string) (url string, stdout, stderr *safeBuffer, wait func() int) {
	t.Helper()
	stdout, stderr = &safeBuffer{}, &safeBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	a := New()
	a.Stdout, a.Stderr, a.Context = stdout, stderr, ctx
	addr := make(chan string, 1)
	a.Listening = func(s string) { addr <- s }
	done := make(chan int, 1)
	go func() { done <- a.Run(append(args, "--addr", "127.0.0.1:0")) }()
	wait = func() int {
		cancel()
		select {
		case code := <-done:
			return code
		case <-time.After(10 * time.Second):
			t.Fatal("the command did not stop when its context ended")
			return -1
		}
	}
	t.Cleanup(func() { cancel() })
	select {
	case s := <-addr:
		return "http://" + s, stdout, stderr, wait
	case code := <-done:
		t.Fatalf("the command exited %d before listening: %s", code, stderr.String())
	case <-time.After(10 * time.Second):
		t.Fatal("the command never listened")
	}
	return "", nil, nil, nil
}

func send(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// eventually polls until check passes: events cross a goroutine between
// being accepted and being queryable.
func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	for range 200 {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never happened: %s", what)
}

const settled = `{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1a","amount":10.5,"currency":"GBP"}}`

func TestServeCatchesValidatesAndStops(t *testing.T) {
	url, _, stderr, wait := start(t, "serve", "--contracts", filepath.Join("..", "contracts", "testdata"))
	if code, body := send(t, "GET", url+"/v1/health", ""); code != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("health: %d %s", code, body)
	}
	if code, body := send(t, "POST", url+"/v1/ingest", settled); code != 202 {
		t.Fatalf("ingest: %d %s", code, body)
	}
	bad := strings.Replace(strings.Replace(settled, "10.5", `"ten"`, 1), "e-1", "e-2", 1)
	send(t, "POST", url+"/v1/ingest", bad)

	var got struct {
		Count  int
		Events []struct {
			ID     string
			Valid  *bool
			Errors []struct{ Path, Message string }
		}
	}
	eventually(t, "both events are queryable", func() bool {
		_, body := send(t, "GET", url+"/v1/events?type=PaymentSettled&where=data.paymentId:p-1a", "")
		_ = json.Unmarshal([]byte(body), &got)
		return got.Count == 2
	})
	if e := got.Events[0]; e.ID != "e-1" || e.Valid == nil || !*e.Valid || len(e.Errors) != 0 {
		t.Errorf("the valid event: %+v", e)
	}
	if e := got.Events[1]; e.Valid == nil || *e.Valid || len(e.Errors) != 1 || e.Errors[0].Path != "data.amount" {
		t.Errorf("the invalid event: %+v", e)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d, want 0: %s", code, stderr.String())
	}
	log := stderr.String()
	for _, want := range []string{"listening on http://127.0.0.1:", "validating: OrderPlaced, PaymentCancelled, PaymentSettled", "PaymentSettled  e-1 · valid", "e-2 · INVALID (data.amount:"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
}

func TestServeQuietAndJSONLogs(t *testing.T) {
	url, _, stderr, wait := start(t, "serve", "--quiet")
	send(t, "POST", url+"/v1/ingest", settled)
	eventually(t, "the event is held", func() bool {
		_, body := send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"count":1`)
	})
	wait()
	if strings.Contains(stderr.String(), "PaymentSettled") {
		t.Errorf("--quiet logged the event:\n%s", stderr.String())
	}

	url, _, stderr, wait = start(t, "serve", "--json")
	send(t, "POST", url+"/v1/ingest", settled)
	eventually(t, "the event is logged", func() bool { return strings.Contains(stderr.String(), `"type":"PaymentSettled"`) })
	wait()
	for _, line := range strings.Split(strings.TrimSpace(stderr.String()), "\n") {
		if !json.Valid([]byte(line)) {
			t.Errorf("--json logged a line that is not JSON: %s", line)
		}
	}
}

func TestTailPrintsJSONLines(t *testing.T) {
	url, stdout, _, wait := start(t, "tail")
	send(t, "POST", url+"/v1/ingest", settled)
	eventually(t, "the event is printed", func() bool { return strings.HasSuffix(stdout.String(), "\n") })
	want := `{"id":"e-1","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1a","amount":10.5,"currency":"GBP"},"valid":null,"errors":[]}` + "\n"
	if got := stdout.String(); got != want {
		t.Errorf("tail printed\n%s\nwant\n%s", got, want)
	}
	if code, body := send(t, "GET", url+"/v1/events", ""); code != 404 || !strings.Contains(body, `"code":"not-found"`) {
		t.Errorf("tail answered /v1/events with %d %s, want the API's 404: it keeps nothing", code, body)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d", code)
	}
}

func TestInitApic(t *testing.T) {
	dir := t.TempDir()
	code, stdout, stderr := run(t, "init", "--apic", "-C", dir, "--url", "http://localhost:9999/")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	path := filepath.Join(dir, EventsFile)
	if !strings.Contains(stdout, "wrote "+path) {
		t.Errorf("stdout: %s", stdout)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"@evicUrl = http://localhost:9999\n",
		"@evicCursor = start\n",
		"# @step I am watching for events",
		"# @step a {type} event is published for {field} {value}",
		"# @retry 20 250ms",
		"# @step no {type} event is published for {field} {value}",
		`"absent": "3s"`,
		"POST {{evicUrl}}/v1/events/search",
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("events.http lacks %q", want)
		}
	}

	// It never overwrites without being told to.
	if code, _, stderr := run(t, "init", "--apic", "-C", dir); code != exitUsage || !strings.Contains(stderr, "--force") {
		t.Errorf("a second init: exit %d %s, want 2 and a mention of --force", code, stderr)
	}
	code, stdout, _ = run(t, "init", "--apic", "-C", dir, "--force", "--json")
	var out struct {
		Written []string
		Skipped []string
	}
	if code != exitOK || json.Unmarshal([]byte(stdout), &out) != nil || len(out.Written) != 1 || out.Written[0] != path || out.Skipped == nil {
		t.Errorf("--force --json: exit %d %s", code, stdout)
	}
	// --apic writes that one file: the agents' part is asked for.
	for _, name := range []string{".claude", ".agents", MCPConfigFile} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			t.Errorf("init --apic wrote %s", name)
		}
	}
}

// init --agents is skill install and mcp install in one, and gentler
// than either: what is there already is kept, not refused.
func TestInitAgents(t *testing.T) {
	dir := t.TempDir()
	mine := filepath.Join(dir, ".claude", "skills", "evic", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(mine), 0o750); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(mine, []byte("edited"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, MCPConfigFile), []byte(`{"mcpServers": {"other": {"command": "x"}}, "note": 1}`), 0o600)

	code, stdout, stderr := run(t, "init", "--agents", "-C", dir, "--url", "http://127.0.0.1:4011", "--json")
	var out struct{ Written, Skipped []string }
	if code != exitOK || json.Unmarshal([]byte(stdout), &out) != nil {
		t.Fatalf("exit %d %s %s", code, stdout, stderr)
	}
	if got, _ := os.ReadFile(mine); string(got) != "edited" {
		t.Error("init --agents overwrote an installed skill")
	}
	if len(out.Skipped) != 2 || !strings.Contains(strings.Join(out.Skipped, " "), filepath.Join(".agents", "skills", "evic")) {
		t.Errorf("skipped: %v", out.Skipped)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents", "skills", "event-design", "SKILL.md")); err != nil {
		t.Errorf("the other skill: %v", err)
	}
	var config struct {
		Note       int
		McpServers map[string]struct {
			Command string
			Args    []string
		}
	}
	raw, _ := os.ReadFile(filepath.Join(dir, MCPConfigFile))
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	if config.Note != 1 || config.McpServers["other"].Command != "x" || strings.Join(config.McpServers["evic"].Args, " ") != "mcp --url http://127.0.0.1:4011" {
		t.Errorf(".mcp.json: %s", raw)
	}
	if _, err := os.Lstat(filepath.Join(dir, EventsFile)); err == nil {
		t.Error("init --agents wrote events.http")
	}

	// Each half can be left out, and --force replaces a skill.
	only := t.TempDir()
	if code, _, stderr := run(t, "init", "--agents", "--no-mcp", "-C", only); code != exitOK {
		t.Fatalf("--no-mcp: exit %d %s", code, stderr)
	}
	if _, err := os.Lstat(filepath.Join(only, MCPConfigFile)); err == nil {
		t.Error("--no-mcp wrote .mcp.json")
	}
	if code, _, _ := run(t, "init", "--agents", "--no-skill", "-C", only); code != exitOK {
		t.Fatal("--no-skill")
	}
	if code, _, _ := run(t, "init", "--agents", "--force", "-C", dir); code != exitOK {
		t.Fatal("--force")
	}
	if got, _ := os.ReadFile(mine); string(got) == "edited" {
		t.Error("--force did not replace the skill")
	}
}

func TestMCPInstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, MCPConfigFile)
	code, stdout, stderr := run(t, "mcp", "install", dir)
	if code != exitOK || !strings.Contains(stdout, "wrote "+path) {
		t.Fatalf("exit %d %s %s", code, stdout, stderr)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"command": "evic"`) || strings.Contains(string(raw), "--url") {
		t.Errorf("the default entry: %s", raw)
	}
	// The same again changes nothing; another address replaces the entry.
	code, stdout, _ = run(t, "mcp", "install", dir, "--json")
	var out struct{ Written, Unchanged []string }
	if code != exitOK || json.Unmarshal([]byte(stdout), &out) != nil || len(out.Written) != 0 || len(out.Unchanged) != 1 || out.Written == nil {
		t.Errorf("a second install: exit %d %s", code, stdout)
	}
	if code, _, _ := run(t, "mcp", "install", dir, "--url", "http://127.0.0.1:4011", "--to", MCPConfigFile, "--to", filepath.Join(".cursor", "mcp.json")); code != exitOK {
		t.Fatal("--to")
	}
	for _, f := range []string{path, filepath.Join(dir, ".cursor", "mcp.json")} {
		if raw, _ := os.ReadFile(f); !strings.Contains(string(raw), "http://127.0.0.1:4011") {
			t.Errorf("%s: %s", f, raw)
		}
	}
	// What it will not rewrite: a file that is not an object, one outside
	// the project, a link, and an address that is not one.
	_ = os.WriteFile(filepath.Join(dir, "list.json"), []byte("[]"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "servers.json"), []byte(`{"mcpServers": []}`), 0o600)
	for name, args := range map[string][]string{
		"not an object":      {"mcp", "install", dir, "--to", "list.json"},
		"servers not object": {"mcp", "install", dir, "--to", "servers.json"},
		"outside":            {"mcp", "install", dir, "--to", filepath.Join("..", "x.json")},
		"a bad address":      {"mcp", "install", dir, "--url", "nope"},
	} {
		if code, _, stderr := run(t, args...); code != exitUsage {
			t.Errorf("%s: exit %d %s", name, code, stderr)
		}
	}
	outside := filepath.Join(t.TempDir(), "theirs.json")
	_ = os.WriteFile(outside, []byte("{}"), 0o600)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("this system does not allow symlinks: %v", err)
	}
	if code, _, stderr := run(t, "mcp", "install", dir, "--to", "link.json"); code != exitUsage || !strings.Contains(stderr, "link") {
		t.Errorf("a link: exit %d %s", code, stderr)
	}
	if got, _ := os.ReadFile(outside); string(got) != "{}" {
		t.Error("install wrote through a link")
	}
}

// The example's events.http is what init writes: a reader copying the
// example gets the same file the command would give them.
func TestExampleEventsFileIsInitsOutput(t *testing.T) {
	got, err := os.ReadFile(filepath.Join("..", "..", "examples", "payments", EventsFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != EventsHTTP("http://"+DefaultAddr) {
		t.Error("examples/payments/events.http is stale: run `task example:init`")
	}
}

func TestUsageErrorsExitTwo(t *testing.T) {
	cases := map[string][]string{
		"init without a target":  {"init"},
		"an unknown flag":        {"serve", "--nope"},
		"an unknown command":     {"catch"},
		"a stray argument":       {"serve", "extra"},
		"a buffer of nothing":    {"serve", "--buffer", "0"},
		"contracts that are not": {"serve", "--contracts", t.TempDir()},
		"an unusable address":    {"serve", "--addr", "not-an-address"},
	}
	for name, args := range cases {
		if code, _, stderr := run(t, args...); code != exitUsage || !strings.HasPrefix(stderr, "evic: ") {
			t.Errorf("%s: exit %d %q, want 2 and a message", name, code, stderr)
		}
	}
	code, _, stderr := run(t, "init", "--json")
	var out struct {
		Error string
		Exit  int
	}
	if code != exitUsage || json.Unmarshal([]byte(stderr), &out) != nil || out.Exit != 2 || out.Error == "" {
		t.Errorf("--json error: exit %d %s", code, stderr)
	}
}

func TestVersion(t *testing.T) {
	if code, stdout, _ := run(t, "version"); code != exitOK || stdout != "evic dev\n" {
		t.Errorf("version: %d %q", code, stdout)
	}
	if code, stdout, _ := run(t, "version", "--json"); code != exitOK || !strings.Contains(stdout, `"version": "dev"`) {
		t.Errorf("version --json: %d %q", code, stdout)
	}
}

// --version is what most people type first: it is read as `evic version`.
func TestVersionFlag(t *testing.T) {
	if code, stdout, _ := run(t, "--version"); code != exitOK || stdout != "evic dev\n" {
		t.Errorf("--version: exit %d, stdout %q", code, stdout)
	}
	if code, stdout, _ := run(t, "--version", "--json"); code != exitOK || !strings.Contains(stdout, `"version": "dev"`) {
		t.Errorf("--version --json: exit %d, stdout %q", code, stdout)
	}
}

// Cobra reads the first backticked word of a flag's usage as the value's
// name, which garbles --help.
func TestFlagUsageHasNoBackticks(t *testing.T) {
	for _, cmd := range New().Root.Commands() {
		for _, text := range []string{cmd.Flags().FlagUsages(), cmd.PersistentFlags().FlagUsages()} {
			if strings.Contains(text, "`") {
				t.Errorf("%s: a flag's usage contains a backtick", cmd.Name())
			}
		}
	}
}

// Colour changes nothing but the colour: with the escapes taken out, a
// coloured line is the plain one.
func TestServeColoursItsLogOnATerminal(t *testing.T) {
	record := func(colour bool) string {
		var out bytes.Buffer
		a := New()
		a.Stderr, a.Colour = &out, colour
		yes, no := true, false
		a.announce("http://127.0.0.1:4010", "webhook", []string{"PaymentSettled"})
		a.logEvent(store.Record{Event: envelope.Event{ID: "e-1", Type: "PaymentSettled", Time: "2026-12-07T10:00:00Z"}, Valid: &yes})
		a.logEvent(store.Record{Event: envelope.Event{ID: "e-2", Type: "PaymentSettled", Time: "2026-12-07T10:00:05Z"}, Valid: &no,
			Errors: []contracts.Problem{{Path: "data.amount", Message: "want a number"}}})
		a.logEvent(store.Record{Event: envelope.Event{ID: "e-3", Type: "PaymentRefunded", Time: "2026-12-07T10:00:09Z"}})
		return out.String()
	}
	plainText, coloured := record(false), record(true)
	if strings.Contains(plainText, "\x1b") {
		t.Errorf("a buffer is not a terminal, and it was coloured: %q", plainText)
	}
	for _, want := range []string{green + "valid" + plain, red + "INVALID" + plain + " (data.amount: want a number)", cyan + "PaymentRefunded" + plain} {
		if !strings.Contains(coloured, want) {
			t.Errorf("the coloured log lacks %q:\n%q", want, coloured)
		}
	}
	if stripped := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(coloured, ""); stripped != plainText {
		t.Errorf("without its colour the log is\n%s\nwant\n%s", stripped, plainText)
	}
}

// A bus flag given nothing, as an unset variable leaves it, is refused:
// read as not given, evic would listen for deliveries and hear nothing.
func TestAnEmptyBusFlagIsRefused(t *testing.T) {
	for _, args := range [][]string{
		{"serve", "--nats", ""}, {"serve", "--bus", ""}, {"serve", "--sns", ""}, {"serve", "--kafka", "", "--topic", "t"},
		{"tail", "--rabbitmq", ""}, {"tail", ""}, {"ui", "--nats", ""},
	} {
		code, _, stderr := run(t, append(args, "--json")...)
		if code != 2 || !strings.Contains(stderr, `"code":"E101"`) || !strings.Contains(stderr, "empty") {
			t.Errorf("%v: exit %d: %s", args, code, stderr)
		}
	}
}

// An event's type and id are its sender's words, and the log is a
// terminal: neither may clear it or forge a line in it.
func TestServeLogsAnEventsTextPlainly(t *testing.T) {
	var out bytes.Buffer
	a := New()
	a.Stderr = &out
	no := false
	a.logEvent(store.Record{Event: envelope.Event{ID: "a\rb\nevic: forged", Type: "x\x1b]0;PWNED\x07\x1b[2J", Time: "t\x1b[0m"}, Valid: &no,
		Errors: []contracts.Problem{{Path: "data\x1b[31m", Message: "bad\u009b0m"}}})
	got := out.String()
	if strings.ContainsAny(got, "\x1b\r\a\u009b") || strings.Count(got, "\n") != 1 {
		t.Errorf("the log line: %q", got)
	}
}

// A project someone else wrote can hold a link named events.http: init
// does not write to wherever it points, forced or not.
func TestInitDoesNotWriteThroughALink(t *testing.T) {
	dir, elsewhere := t.TempDir(), filepath.Join(t.TempDir(), "victim")
	link := filepath.Join(dir, EventsFile)
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	if code, _, stderr := run(t, "init", "--apic", "-C", dir); code != exitUsage || !strings.Contains(stderr, "already exists") {
		t.Errorf("exit %d: %s", code, stderr)
	}
	if code, _, stderr := run(t, "init", "--apic", "-C", dir, "--force"); code != exitOK {
		t.Errorf("--force: exit %d: %s", code, stderr)
	}
	if _, err := os.Stat(elsewhere); err == nil {
		t.Error("the link's target was written")
	}
	if info, err := os.Lstat(link); err != nil || !info.Mode().IsRegular() {
		t.Errorf("events.http is not a file of its own: %v", err)
	}
}

func TestInitChecksTheURL(t *testing.T) {
	for _, url := range []string{"http://localhost:4010\nDELETE http://example.com/", "localhost:4010", "ftp://localhost", "http://"} {
		dir := t.TempDir()
		if code, _, stderr := run(t, "init", "--apic", "-C", dir, "--url", url); code != exitUsage || !strings.Contains(stderr, "E") {
			t.Errorf("%q: exit %d: %s", url, code, stderr)
		}
		if _, err := os.Stat(filepath.Join(dir, EventsFile)); err == nil {
			t.Errorf("%q: the file was written", url)
		}
	}
}
