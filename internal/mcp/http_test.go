package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// post sends one body to the handler and returns the status and what
// came back.
func post(t *testing.T, h http.Handler, body string, header ...string) (int, string, http.Header) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	raw, _ := io.ReadAll(rec.Body)
	return rec.Code, string(raw), rec.Header()
}

func TestHTTPAnswersAMessage(t *testing.T) {
	h := echo().Handler("")
	code, body, header := post(t, h, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	var got struct {
		ID     int
		Result struct {
			ProtocolVersion string
			ServerInfo      struct{ Name string }
		}
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if got.ID != 1 || got.Result.ProtocolVersion != "2025-06-18" || got.Result.ServerInfo.Name != "evic" || header.Get("Content-Type") != "application/json" {
		t.Errorf("initialize: %s %v", body, header)
	}

	code, body, _ = post(t, h, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{"say":"hello"}}}`,
		"MCP-Protocol-Version", "2025-06-18", "Content-Type", "application/json; charset=utf-8")
	if code != http.StatusOK || !strings.Contains(body, `"said":"hello"`) {
		t.Errorf("a call: %d %s", code, body)
	}

	// A notification gets no answer, and neither does a batch of them.
	for _, message := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`[{"jsonrpc":"2.0","method":"notifications/initialized"}]`,
	} {
		if code, body, _ := post(t, h, message); code != http.StatusAccepted || body != "" {
			t.Errorf("%s: %d %q", message, code, body)
		}
	}
	code, body, _ = post(t, h, `[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":2,"method":"tools/list"}]`)
	var batch []struct{ ID int }
	if err := json.Unmarshal([]byte(body), &batch); err != nil || code != http.StatusOK || len(batch) != 2 || batch[1].ID != 2 {
		t.Errorf("a batch: %d %s", code, body)
	}
	if code, body, _ := post(t, h, `nonsense`); code != http.StatusOK || !strings.Contains(body, "-32700") {
		t.Errorf("not JSON: %d %s", code, body)
	}
}

func TestHTTPRefusesWhatIsNotTheProtocol(t *testing.T) {
	h := echo().Handler("")
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for name, c := range map[string]struct {
		method, path string
		header       []string
		want         int
	}{
		"a stream":          {http.MethodGet, Path, nil, http.StatusMethodNotAllowed},
		"ending a session":  {http.MethodDelete, Path, nil, http.StatusMethodNotAllowed},
		"another path":      {http.MethodPost, "/", nil, http.StatusNotFound},
		"a form":            {http.MethodPost, Path, []string{"Content-Type", "text/plain"}, http.StatusUnsupportedMediaType},
		"a version unknown": {http.MethodPost, Path, []string{"MCP-Protocol-Version", "1999-01-01"}, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(c.method, c.path, strings.NewReader(ping))
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(c.header); i += 2 {
			req.Header.Set(c.header[i], c.header[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want || !strings.Contains(rec.Body.String(), `"error"`) {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, c.want)
		}
		if c.want == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != http.MethodPost {
			t.Errorf("%s: Allow is %q", name, rec.Header().Get("Allow"))
		}
	}
	if code, _, _ := post(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping","params":"`+strings.Repeat("x", maxMessage)+`"}`); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a message too large: %d", code)
	}
}

func TestHTTPAsksForItsToken(t *testing.T) {
	h := echo().Handler("s3cret")
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for name, header := range map[string][]string{
		"none":       nil,
		"wrong":      {"Authorization", "Bearer s3cre"},
		"not bearer": {"Authorization", "Basic s3cret"},
		"empty":      {"Authorization", "Bearer "},
	} {
		code, body, got := post(t, h, ping, header...)
		if code != http.StatusUnauthorized || got.Get("WWW-Authenticate") != "Bearer" || strings.Contains(body, "result") {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	if code, body, _ := post(t, h, ping, "Authorization", "Bearer s3cret"); code != http.StatusOK || !strings.Contains(body, `"result"`) {
		t.Errorf("the token: %d %s", code, body)
	}
	// Without a token set, none is asked for and one sent does no harm.
	if code, _, _ := post(t, echo().Handler(""), ping, "Authorization", "Bearer anything"); code != http.StatusOK {
		t.Errorf("no token wanted: %d", code)
	}
}
