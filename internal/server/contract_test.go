package server

// These tests pin the contract in the site's http-api.md: the routes, the
// parameters, every response body byte for byte and every error code.
// events.http files in other people's repositories depend on them, so a
// test here changes only when the contract gains something; a change to
// an existing expectation is a breaking change and belongs under /v2.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker/webhook"
	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/envelope"
	"github.com/hungovercoders/evic/internal/store"
)

const (
	settled1 = `{"id":"e-1","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1","amount":10.5,"customer":{"name":"Jo Bloggs"},"at":"2026-12-07T10:00:00Z"},"valid":true,"errors":[]}`
	settled2 = `{"id":"e-2","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:01Z","data":{"paymentId":"p-2","amount":"ten"},"valid":false,"errors":[{"path":"data.amount","message":"type: ten has type \"string\", want \"number\""}]}`
	refund   = `{"id":"e-3","type":"RefundIssued","source":"refunds-api","time":"2026-12-07T10:00:02Z","data":{"paymentId":"p-1"},"valid":null,"errors":[]}`
)

// fixture is a server holding three events: a valid one, an invalid one
// and one no contract covers.
func fixture(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	st := store.New(100)
	yes, no := true, false
	add := func(id, typ, source, at, data string, valid *bool, problems []contracts.Problem) {
		st.Add(envelope.Event{ID: id, Type: typ, Source: source, Time: at, Data: json.RawMessage(data)}, valid, problems)
	}
	add("e-1", "PaymentSettled", "payments-api", "2026-12-07T10:00:00Z", `{"paymentId":"p-1","amount":10.5,"customer":{"name":"Jo Bloggs"},"at":"2026-12-07T10:00:00Z"}`, &yes, nil)
	add("e-2", "PaymentSettled", "payments-api", "2026-12-07T10:00:01Z", `{"paymentId":"p-2","amount":"ten"}`, &no,
		[]contracts.Problem{{Path: "data.amount", Message: `type: ten has type "string", want "number"`}})
	add("e-3", "RefundIssued", "refunds-api", "2026-12-07T10:00:02Z", `{"paymentId":"p-1"}`, nil, nil)
	srv := &Server{Store: st, Version: "1.2.3", Adapter: "webhook", Ingest: webhook.New().Handler()}
	srv.Ready()
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st
}

var cursorField = regexp.MustCompile(`"cursor":"[0-9a-z]+\.[0-9]+"`)

// call sends a request and returns the status and the body, with the
// cursor (which differs run to run) replaced by <cursor>.
func call(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("%s %s: Content-Type %q, want application/json", method, url, ct)
	}
	return resp.StatusCode, cursorField.ReplaceAllString(strings.TrimSpace(string(raw)), `"cursor":"<cursor>"`)
}

func events(list ...string) string {
	return `{"count":` + string(rune('0'+len(list))) + `,"cursor":"<cursor>","events":[` + strings.Join(list, ",") + `]}`
}

func TestContractEvents(t *testing.T) {
	ts, _ := fixture(t)
	cases := []struct{ name, query, want string }{
		{"everything, oldest first", "", events(settled1, settled2, refund)},
		{"by type", "type=PaymentSettled", events(settled1, settled2)},
		{"type is exact", "type=paymentsettled", events()},
		{"one condition", "where=data.paymentId:p-1", events(settled1, refund)},
		{"type and a condition", "type=PaymentSettled&where=data.paymentId:p-1", events(settled1)},
		{"conditions are ANDed", "where=data.paymentId:p-1&where=source:refunds-api", events(refund)},
		{"a nested path", "where=data.customer.name:Jo%20Bloggs", events(settled1)},
		{"a space as +", "where=data.customer.name:Jo+Bloggs", events(settled1)},
		{"a value with colons", "where=data.at:2026-12-07T10:00:00Z", events(settled1)},
		{"an encoded colon", "where=data.at%3A2026-12-07T10%3A00%3A00Z", events(settled1)},
		{"a number by value", "where=data.amount:10.50", events(settled1)},
		{"a quoted value matches strings only", `where=data.amount:%2210.5%22`, events()},
		{"detail is data", "where=detail.paymentId:p-2", events(settled2)},
		{"a top-level field", "where=id:e-3", events(refund)},
		{"nothing matches", "type=PaymentSettled&where=data.paymentId:p-9", `{"count":0,"cursor":"<cursor>","events":[]}`},
		{"since start is everything", "since=start&type=RefundIssued", events(refund)},
		{"an empty since is everything", "since=&type=RefundIssued", events(refund)},
	}
	for _, c := range cases {
		status, got := call(t, http.MethodGet, ts.URL+"/v1/events?"+c.query, "")
		if status != http.StatusOK || got != c.want {
			t.Errorf("%s: GET /v1/events?%s\n got %d %s\nwant 200 %s", c.name, c.query, status, got, c.want)
		}
	}
}

func TestContractSince(t *testing.T) {
	ts, st := fixture(t)
	resp, err := http.Get(ts.URL + "/v1/events?type=nothing")
	if err != nil {
		t.Fatal(err)
	}
	var first struct{ Cursor string }
	_ = json.NewDecoder(resp.Body).Decode(&first)
	_ = resp.Body.Close()

	if _, got := call(t, http.MethodGet, ts.URL+"/v1/events?since="+first.Cursor, ""); got != events() {
		t.Errorf("since the cursor, before anything new: %s", got)
	}
	st.Add(envelope.Event{ID: "e-4", Type: "PaymentSettled", Source: "payments-api", Time: "2026-12-07T10:00:03Z", Data: json.RawMessage(`{"paymentId":"p-4"}`)}, nil, nil)
	want := events(`{"id":"e-4","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:03Z","data":{"paymentId":"p-4"},"valid":null,"errors":[]}`)
	if _, got := call(t, http.MethodGet, ts.URL+"/v1/events?since="+first.Cursor, ""); got != want {
		t.Errorf("since the cursor:\n got %s\nwant %s", got, want)
	}
}

func TestContractAbsent(t *testing.T) {
	ts, st := fixture(t)

	start := time.Now()
	status, got := call(t, http.MethodGet, ts.URL+"/v1/events?type=PaymentFailed&absent=80ms", "")
	want := `{"count":0,"cursor":"<cursor>","events":[],"absent":{"window":"80ms","held":true}}`
	if status != http.StatusOK || got != want {
		t.Errorf("a window that holds:\n got %d %s\nwant 200 %s", status, got, want)
	}
	if time.Since(start) < 80*time.Millisecond {
		t.Error("a window that holds returned before it closed")
	}

	// An event already held breaks the window at once.
	start = time.Now()
	status, got = call(t, http.MethodGet, ts.URL+"/v1/events?type=RefundIssued&absent=30s", "")
	want = `{"count":1,"cursor":"<cursor>","events":[` + refund + `],"absent":{"window":"30s","held":false}}`
	if status != http.StatusOK || got != want {
		t.Errorf("a window broken by a held event:\n got %d %s\nwant 200 %s", status, got, want)
	}

	// So does one that arrives while it is open.
	go func() {
		time.Sleep(50 * time.Millisecond)
		st.Add(envelope.Event{ID: "e-5", Type: "PaymentFailed", Source: "payments-api", Time: "2026-12-07T10:00:04Z", Data: json.RawMessage(`{}`)}, nil, nil)
	}()
	status, got = call(t, http.MethodGet, ts.URL+"/v1/events?type=PaymentFailed&absent=30s", "")
	want = `{"count":1,"cursor":"<cursor>","events":[{"id":"e-5","type":"PaymentFailed","source":"payments-api","time":"2026-12-07T10:00:04Z","data":{},"valid":null,"errors":[]}],"absent":{"window":"30s","held":false}}`
	if status != http.StatusOK || got != want {
		t.Errorf("a window broken by an arriving event:\n got %d %s\nwant 200 %s", status, got, want)
	}
	if time.Since(start) > 10*time.Second {
		t.Error("a broken window was waited out")
	}
}

func TestContractSearchIsTheSameQueryInABody(t *testing.T) {
	ts, _ := fixture(t)
	cases := []struct{ name, body, want string }{
		{"no filters", `{}`, events(settled1, settled2, refund)},
		{"type and conditions", `{"type":"PaymentSettled","where":["data.paymentId:p-1","data.customer.name:Jo Bloggs"]}`, events(settled1)},
		{"since start", `{"type":"RefundIssued","since":"start"}`, events(refund)},
		{"absent", `{"type":"PaymentFailed","absent":"50ms"}`, `{"count":0,"cursor":"<cursor>","events":[],"absent":{"window":"50ms","held":true}}`},
	}
	for _, c := range cases {
		status, got := call(t, http.MethodPost, ts.URL+"/v1/events/search", c.body)
		if status != http.StatusOK || got != c.want {
			t.Errorf("%s: POST /v1/events/search %s\n got %d %s\nwant 200 %s", c.name, c.body, status, got, c.want)
		}
	}
}

func TestContractErrors(t *testing.T) {
	ts, _ := fixture(t)
	cases := []struct {
		name, method, path, body string
		status                   int
		code, param              string
	}{
		{"where without a colon", "GET", "/v1/events?where=data.paymentId", "", 400, "bad-where", "where"},
		{"where on an unknown field", "GET", "/v1/events?where=paymentId:p-1", "", 400, "bad-where", "where"},
		{"where with a broken index", "GET", "/v1/events?where=data.items[x]:1", "", 400, "bad-where", "where"},
		{"a cursor evic did not issue", "GET", "/v1/events?since=42", "", 400, "bad-since", "since"},
		{"a cursor from another run", "GET", "/v1/events?since=abc123.4", "", 400, "bad-since", "since"},
		{"absent is not a duration", "GET", "/v1/events?absent=soon", "", 400, "bad-absent", "absent"},
		{"absent is zero", "GET", "/v1/events?absent=0s", "", 400, "bad-absent", "absent"},
		{"absent is too long", "GET", "/v1/events?absent=6m", "", 400, "bad-absent", "absent"},
		{"an unknown parameter", "GET", "/v1/events?wher=data.x:1", "", 400, "unknown-param", "wher"},
		{"type twice", "GET", "/v1/events?type=A&type=B", "", 400, "bad-type", "type"},
		{"a broken query string", "GET", "/v1/events?where=%zz", "", 400, "bad-query", ""},
		{"search: not JSON", "POST", "/v1/events/search", "type=A", 400, "bad-body", ""},
		{"search: an unknown field", "POST", "/v1/events/search", `{"wher":[]}`, 400, "bad-body", ""},
		{"search: two documents", "POST", "/v1/events/search", `{}{}`, 400, "bad-body", ""},
		{"search: null", "POST", "/v1/events/search", `null`, 400, "bad-body", ""},
		{"search: an array", "POST", "/v1/events/search", `[]`, 400, "bad-body", ""},
		{"a character after a bracket", "GET", "/v1/events?where=data.items[0]x:1", "", 400, "bad-where", "where"},
		{"search: a bad condition", "POST", "/v1/events/search", `{"where":["nope"]}`, 400, "bad-where", "where"},
		{"search: a bad window", "POST", "/v1/events/search", `{"absent":"soon"}`, 400, "bad-absent", "absent"},
		{"the unversioned path", "GET", "/events", "", 404, "not-found", ""},
		{"POST to events", "POST", "/v1/events", "", 405, "method-not-allowed", ""},
		{"GET to search", "GET", "/v1/events/search", "", 405, "method-not-allowed", ""},
		{"ingest: not an event", "POST", "/v1/ingest", `{"hello":"world"}`, 400, "bad-event", ""},
	}
	for _, c := range cases {
		status, raw := call(t, c.method, ts.URL+c.path, c.body)
		var got struct {
			Error struct{ Code, Param, Message string }
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Errorf("%s: the body is not JSON: %s", c.name, raw)
			continue
		}
		if status != c.status || got.Error.Code != c.code || got.Error.Param != c.param || got.Error.Message == "" {
			t.Errorf("%s: %s %s\n got %d %s\nwant %d code=%s param=%s and a message", c.name, c.method, c.path, status, raw, c.status, c.code, c.param)
		}
	}
	// One error body in full: the shape, not only the fields.
	_, got := call(t, "GET", ts.URL+"/v1/events?wher=x", "")
	want := `{"error":{"code":"unknown-param","param":"wher","message":"unknown parameter \"wher\": the parameters are type, where, since and absent"}}`
	if got != want {
		t.Errorf("the error body:\n got %s\nwant %s", got, want)
	}
}

func TestContractHealth(t *testing.T) {
	srv := &Server{Store: store.New(10), Version: "1.2.3", Adapter: "webhook"}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	status, got := call(t, "GET", ts.URL+"/v1/health", "")
	if want := `{"status":"starting","version":"1.2.3","adapter":"webhook","buffered":0}`; status != 503 || got != want {
		t.Errorf("before the adapter is open:\n got %d %s\nwant 503 %s", status, got, want)
	}
	srv.Ready()
	srv.Store.Add(envelope.Event{Type: "A", Data: json.RawMessage(`{}`)}, nil, nil)
	status, got = call(t, "GET", ts.URL+"/v1/health", "")
	if want := `{"status":"ok","version":"1.2.3","adapter":"webhook","buffered":1}`; status != 200 || got != want {
		t.Errorf("once listening:\n got %d %s\nwant 200 %s", status, got, want)
	}
}

func TestContractIngest(t *testing.T) {
	ts, _ := fixture(t)
	one := `{"specversion":"1.0","type":"A","source":"s","data":{}}`
	for body, want := range map[string]string{
		one:                         `{"accepted":1}`,
		"[" + one + "," + one + "]": `{"accepted":2}`,
	} {
		status, got := call(t, "POST", ts.URL+"/v1/ingest", body)
		if status != http.StatusAccepted || got != want {
			t.Errorf("POST /v1/ingest %s: got %d %s, want 202 %s", body, status, got, want)
		}
	}
}

// With --reconnect a lost connection no longer ends the run, so the API
// says where evic was away: gaps on an answer whose question covers one,
// 503 gap for an absent window that could not be vouched for, and 503
// reconnecting from /v1/health meanwhile.
func TestContractGaps(t *testing.T) {
	ts, st := fixture(t)
	_, before := call(t, "GET", ts.URL+"/v1/events?type=nothing", "")
	if before != `{"count":0,"cursor":"<cursor>","events":[]}` {
		t.Fatalf("with no gap an answer has no gaps field: %s", before)
	}
	lost := time.Date(2026, 12, 7, 10, 0, 5, 0, time.UTC)
	st.Lost(lost)

	status, got := call(t, "GET", ts.URL+"/v1/events?type=RefundIssued", "")
	if want := `{"count":1,"cursor":"<cursor>","events":[` + refund + `],"gaps":[{"from":"2026-12-07T10:00:05Z"}]}`; status != 200 || got != want {
		t.Errorf("while away:\n got %d %s\nwant 200 %s", status, got, want)
	}
	status, got = call(t, "GET", ts.URL+"/v1/events?type=nothing&absent=5s", "")
	if want := `{"error":{"code":"gap","message":"evic was not listening from 2026-12-07T10:00:05Z and is still reconnecting: it cannot say that nothing was published"}}`; status != 503 || got != want {
		t.Errorf("an absent window while away:\n got %d %s\nwant 503 %s", status, got, want)
	}

	st.Recovered(lost.Add(3 * time.Second))
	gaps := `"gaps":[{"from":"2026-12-07T10:00:05Z","to":"2026-12-07T10:00:08Z"}]`
	status, got = call(t, "GET", ts.URL+"/v1/events?type=nothing", "")
	if want := `{"count":0,"cursor":"<cursor>","events":[],` + gaps + `}`; status != 200 || got != want {
		t.Errorf("after the gap, asked from the start:\n got %d %s\nwant 200 %s", status, got, want)
	}
	status, got = call(t, "POST", ts.URL+"/v1/events/search", `{"type":"nothing","absent":"50ms"}`)
	if want := `{"error":{"code":"gap","message":"evic was not listening from 2026-12-07T10:00:05Z to 2026-12-07T10:00:08Z: it cannot say that nothing was published"}}`; status != 503 || got != want {
		t.Errorf("an absent window across the gap:\n got %d %s\nwant 503 %s", status, got, want)
	}
	// A match is still an answer: the window did not hold, and the gap
	// is reported beside it.
	status, got = call(t, "GET", ts.URL+"/v1/events?type=RefundIssued&absent=50ms", "")
	if want := `{"count":1,"cursor":"<cursor>","events":[` + refund + `],"absent":{"window":"50ms","held":false},` + gaps + `}`; status != 200 || got != want {
		t.Errorf("an absent window that saw an event:\n got %d %s\nwant 200 %s", status, got, want)
	}

	// A cursor taken once evic is listening again is past the gap.
	resp, err := http.Get(ts.URL + "/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	var body struct{ Cursor string }
	_ = json.NewDecoder(resp.Body).Decode(&body)
	_ = resp.Body.Close()
	status, got = call(t, "GET", ts.URL+"/v1/events?absent=50ms&since="+body.Cursor, "")
	if want := `{"count":0,"cursor":"<cursor>","events":[],"absent":{"window":"50ms","held":true}}`; status != 200 || got != want {
		t.Errorf("an absent window after the gap:\n got %d %s\nwant 200 %s", status, got, want)
	}
}

func TestContractHealthReconnecting(t *testing.T) {
	srv := &Server{Store: store.New(10), Version: "1.2.3", Adapter: "nats"}
	srv.Ready()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	srv.Away(true)
	status, got := call(t, "GET", ts.URL+"/v1/health", "")
	if want := `{"status":"reconnecting","version":"1.2.3","adapter":"nats","buffered":0}`; status != 503 || got != want {
		t.Errorf("while reconnecting:\n got %d %s\nwant 503 %s", status, got, want)
	}
	srv.Away(false)
	if status, _ := call(t, "GET", ts.URL+"/v1/health", ""); status != 200 {
		t.Errorf("once listening again: %d, want 200", status)
	}
}
