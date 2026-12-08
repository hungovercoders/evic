package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hungovercoders/evic/internal/cli"
	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/envelope"
	"github.com/hungovercoders/evic/internal/server"
	"github.com/hungovercoders/evic/internal/store"
	"github.com/hungovercoders/evic/scripts/internal/gen"
)

func TestSchemasAreCurrent(t *testing.T) {
	files, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	if err := gen.Sync(files, true, "task schemas"); err != nil {
		t.Error(err)
	}
}

// valid checks a document evic really wrote against its schema.
func valid(t *testing.T, name string, document []byte) {
	t.Helper()
	all, err := Schemas()
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := all[name].Resolve(nil)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var value any
	if err := json.Unmarshal(document, &value); err != nil {
		t.Fatalf("%s: evic wrote something that is not JSON: %s", name, document)
	}
	if err := resolved.Validate(value); err != nil {
		t.Errorf("%s: evic's own output breaks its schema: %v\n%s", name, err, document)
	}
}

func TestTheAPIsAnswersMatchTheirSchemas(t *testing.T) {
	st := store.New(10)
	yes, no := true, false
	st.Add(envelope.Event{ID: "e-1", Type: "PaymentSettled", Source: "s", Time: "2026-12-07T10:00:00Z", Data: json.RawMessage(`{"n":1}`)}, &yes, nil)
	st.Add(envelope.Event{ID: "e-2", Type: "PaymentSettled", Source: "s", Time: "2026-12-07T10:00:01Z", Data: json.RawMessage(`null`)}, &no,
		[]contracts.Problem{{Path: "data", Message: "missing"}})
	st.Add(envelope.Event{ID: "e-3", Type: "Other", Source: "s", Time: "2026-12-07T10:00:02Z", Data: json.RawMessage(`"text"`)}, nil, nil)
	srv := &server.Server{Store: st, Version: "test", Adapter: "webhook"}
	api := httptest.NewServer(srv.Handler())
	defer api.Close()
	get := func(method, path, body string) []byte {
		req, _ := http.NewRequest(method, api.URL+path, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return raw
	}

	events := get("GET", "/v1/events", "")
	valid(t, "events", events)
	valid(t, "events", get("GET", "/v1/events?type=Nothing&absent=10ms", ""))
	valid(t, "events", get("POST", "/v1/events/search", `{"type":"Other","where":["source:s"],"since":"start"}`))
	valid(t, "error", get("GET", "/v1/events?wher=x", ""))
	valid(t, "error", get("GET", "/v1/nope", ""))
	valid(t, "health", get("GET", "/v1/health", ""))
	srv.Ready()
	valid(t, "health", get("GET", "/v1/health", ""))
	valid(t, "search", []byte(`{"type":"PaymentSettled","where":["data.paymentId:p-1"],"since":"start","absent":"3s"}`))
	valid(t, "search", []byte(`{}`))

	var body struct{ Events []json.RawMessage }
	if err := json.Unmarshal(events, &body); err != nil || len(body.Events) != 3 {
		t.Fatalf("events: %s", events)
	}
	for _, event := range body.Events {
		valid(t, "event", event)
	}
}

func TestCLIErrorMatchesItsSchema(t *testing.T) {
	var stderr bytes.Buffer
	app := cli.New()
	app.Stdout, app.Stderr = io.Discard, &stderr
	if code := app.Run([]string{"serve", "--nope", "--json"}); code != 2 {
		t.Fatalf("exit %d", code)
	}
	valid(t, "cli-error", stderr.Bytes())
	var got, want map[string]any
	_ = json.Unmarshal(stderr.Bytes(), &got)
	raw, _ := json.Marshal(cliError{})
	_ = json.Unmarshal(raw, &want)
	for field := range got {
		if _, ok := want[field]; !ok {
			t.Errorf("the CLI's error has a field %q the schema does not describe", field)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the CLI's error has %d fields and its schema %d", len(got), len(want))
	}
}
