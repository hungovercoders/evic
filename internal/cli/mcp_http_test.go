package cli

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// startMCP runs evic mcp --http on a free loopback port until the test
// ends, and returns the endpoint and what the command printed.
func startMCP(t *testing.T, args ...string) (endpoint string, stdout *safeBuffer, wait func() int) {
	t.Helper()
	stdout = &safeBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	a := New()
	a.Stdout, a.Stderr, a.Context = stdout, &safeBuffer{}, ctx
	addr := make(chan string, 1)
	a.Listening = func(s string) { addr <- s }
	done := make(chan int, 1)
	go func() { done <- a.Run(append([]string{"mcp", "--http", "127.0.0.1:0"}, args...)) }()
	t.Cleanup(cancel)
	wait = func() int {
		cancel()
		select {
		case code := <-done:
			return code
		case <-time.After(10 * time.Second):
			t.Fatal("evic mcp --http did not stop when its context ended")
			return -1
		}
	}
	select {
	case s := <-addr:
		return "http://" + s + "/mcp", stdout, wait
	case code := <-done:
		t.Fatalf("evic mcp --http exited %d before listening", code)
	case <-time.After(10 * time.Second):
		t.Fatal("evic mcp --http never listened")
	}
	return "", nil, nil
}

// ask posts one protocol message with the headers given.
func ask(t *testing.T, endpoint, body string, header ...string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		if header[i] == "Host" {
			req.Host = header[i+1]
			continue
		}
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// The tools over HTTP are the tools over stdio: they ask the same evic.
func TestMCPOverHTTP(t *testing.T) {
	evic, _, _, _ := start(t, "serve", "--quiet")
	send(t, http.MethodPost, evic+"/v1/ingest", `{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"t","data":{"paymentId":"p-1"}}`)
	// An ingested event is queryable a moment later, not at once.
	eventually(t, "the event is held", func() bool {
		_, body := send(t, http.MethodGet, evic+"/v1/events?type=PaymentSettled", "")
		return strings.Contains(body, "e-1")
	})

	endpoint, stdout, wait := startMCP(t, "--url", evic)
	if !strings.Contains(stdout.String(), "listening on "+endpoint+", for this machine only") {
		t.Errorf("what it said: %s", stdout.String())
	}
	code, body := ask(t, endpoint, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if code != http.StatusOK || !strings.Contains(body, `"name":"evic"`) {
		t.Fatalf("initialize: %d %s", code, body)
	}
	if code, body := ask(t, endpoint, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted || body != "" {
		t.Errorf("a notification: %d %s", code, body)
	}
	code, body = ask(t, endpoint, call(2, "events", `{"type":"PaymentSettled","where":["data.paymentId:p-1"]}`))
	if code != http.StatusOK || !strings.Contains(body, `"isError":false`) || !strings.Contains(body, "e-1") {
		t.Errorf("events: %d %s", code, body)
	}

	// A page in a browser is kept out, as it is from evic serve.
	for name, header := range map[string][]string{
		"another site":   {"Origin", "https://example.com"},
		"cross-site":     {"Sec-Fetch-Site", "cross-site"},
		"a rebound name": {"Host", "evil.example.com"},
	} {
		if code, body := ask(t, endpoint, call(3, "health", `{}`), header...); code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	if code := wait(); code != exitOK {
		t.Errorf("exit %d on interrupt", code)
	}
}

func TestMCPOverHTTPWithAToken(t *testing.T) {
	t.Setenv("EVIC_MCP_TOKEN", "from-the-environment")
	endpoint, stdout, _ := startMCP(t, "--json")
	if !strings.Contains(stdout.String(), `"auth": "bearer"`) || !strings.Contains(stdout.String(), `"listening": "`+endpoint+`"`) {
		t.Errorf("what it said: %s", stdout.String())
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	if code, _ := ask(t, endpoint, ping); code != http.StatusUnauthorized {
		t.Errorf("no token: %d", code)
	}
	if code, _ := ask(t, endpoint, ping, "Authorization", "Bearer from-the-environment"); code != http.StatusOK {
		t.Errorf("the token: %d", code)
	}

	// --token wins over the environment.
	endpoint, _, _ = startMCP(t, "--token", "from-the-flag")
	if code, _ := ask(t, endpoint, ping, "Authorization", "Bearer from-the-environment"); code != http.StatusUnauthorized {
		t.Errorf("the environment's token against --token: %d", code)
	}
	if code, _ := ask(t, endpoint, ping, "Authorization", "Bearer from-the-flag"); code != http.StatusOK {
		t.Errorf("--token: %d", code)
	}
}

func TestMCPOverHTTPNeedsATokenOffLoopback(t *testing.T) {
	t.Setenv("EVIC_MCP_TOKEN", "")
	for name, c := range map[string]struct {
		args []string
		code string
	}{
		"every interface":       {[]string{"mcp", "--http", "0.0.0.0:0"}, "E101"},
		"a token and no --http": {[]string{"mcp", "--token", "x"}, "E101"},
		"not an address":        {[]string{"mcp", "--http", "nowhere"}, "E103"},
	} {
		if code, _, stderr := run(t, c.args...); code != exitUsage || !strings.Contains(stderr, c.code) {
			t.Errorf("%s: exit %d %s", name, code, stderr)
		}
	}
}
