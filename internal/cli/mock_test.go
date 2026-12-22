package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var mockContracts = filepath.Join("..", "contracts", "testmock")

// These pin /v1/mock as contract_test.go pins the rest of the API: its
// bodies byte for byte, bar the time.
func TestMockPublishesWhenAsked(t *testing.T) {
	url, stdout, stderr, wait := start(t, "mock", "--contracts", mockContracts, "--every", "0", "--source", "orders-api")

	code, body := send(t, "GET", url+"/v1/mock", "")
	wantTypes := `{"types":[{"type":"OrderPlaced","data":{"channel":"web","code":"stringxx","currency":"GBP","customer":{"contact":{"email":"someone@example.com"},"name":"string","referredBy":{"name":"string"}},"gift":true,"lines":[{"sku":"A1"},{"sku":"A1"}],"note":"string","orderId":"00000000-0000-4000-8000-000000000000","placedAt":"2026-01-01T00:00:00Z","quantity":4,"short":"str","status":"placed","total":0.5},"valid":true,"errors":[]},` +
		`{"type":"OrderShipped","data":{"carrier":"Royal Mail","orderId":"o-1"},"valid":true,"errors":[]},` +
		`{"type":"OrderTagged","data":{"labels":["string","string"],"tag":"t-0"},"valid":false,"errors":[{"path":"data.labels","message":"uniqueItems: array items 1 and 0 are equal"}]}]}`
	if code != 200 || strings.TrimSpace(body) != wantTypes {
		t.Errorf("GET /v1/mock:\n got %d %s\nwant 200 %s", code, body, wantTypes)
	}

	// Asked for an event, with part of its payload chosen.
	code, body = send(t, "POST", url+"/v1/mock", `{"type":"OrderShipped","data":{"orderId":"o-9"}}`)
	at := between(body, `"time":"`, `"`)
	want := `{"event":{"id":"mock-1","type":"OrderShipped","source":"orders-api","time":"` + at + `","data":{"carrier":"Royal Mail","orderId":"o-9"},"valid":true,"errors":[]}}`
	if code != 200 || strings.TrimSpace(body) != want || at == "" {
		t.Errorf("POST /v1/mock:\n got %d %s\nwant 200 %s", code, body, want)
	}
	// The next of the type takes the message's next example, and a
	// change that breaks the contract is published and called invalid.
	_, body = send(t, "POST", url+"/v1/mock", `{"type":"OrderShipped"}`)
	if !strings.Contains(body, `"id":"mock-2"`) || !strings.Contains(body, `"data":{"carrier":"DPD","orderId":"o-2"}`) {
		t.Errorf("the second OrderShipped: %s", body)
	}
	_, body = send(t, "POST", url+"/v1/mock", `{"type":"OrderShipped","data":{"carrier":7,"customer":{"name":"Jo"}}}`)
	if !strings.Contains(body, `"data":{"carrier":7,"customer":{"name":"Jo"},"orderId":"o-1"},"valid":false,"errors":[{"path":"data.carrier"`) {
		t.Errorf("a change that breaks the contract: %s", body)
	}

	// What was published is heard like any event.
	eventually(t, "the three events are queryable", func() bool {
		_, body = send(t, "GET", url+"/v1/events?type=OrderShipped", "")
		return strings.Contains(body, `"count":3`)
	})
	if _, body := send(t, "GET", url+"/v1/events?where=data.orderId:o-9", ""); !strings.Contains(body, `"count":1`) || !strings.Contains(body, `"id":"mock-1"`) {
		t.Errorf("asking for the event that was asked for: %s", body)
	}
	// Nothing is published that was not asked for.
	if _, body := send(t, "GET", url+"/v1/events?type=OrderPlaced&absent=200ms", ""); !strings.Contains(body, `"held":true`) {
		t.Errorf("with --every 0 an event arrived unasked: %s", body)
	}
	// The rest of the API is still there.
	if code, _ := send(t, "GET", url+"/v1/health", ""); code != 200 {
		t.Errorf("health: %d", code)
	}

	for _, c := range []struct{ name, method, body, code string }{
		{"a type no contract has", "POST", `{"type":"Nope"}`, `"code":"bad-type","param":"type"`},
		{"no type", "POST", `{}`, `"code":"bad-type","param":"type"`},
		{"a field it does not know", "POST", `{"type":"OrderShipped","count":2}`, `"code":"bad-body"`},
		{"not JSON", "POST", `nonsense`, `"code":"bad-body"`},
		{"null", "POST", `null`, `"code":"bad-body"`},
		{"two objects", "POST", `{"type":"OrderShipped"}{}`, `"code":"bad-body"`},
	} {
		if status, body := send(t, c.method, url+"/v1/mock", c.body); status != 400 || !strings.Contains(body, c.code) {
			t.Errorf("%s: %d %s, want 400 %s", c.name, status, body, c.code)
		}
	}
	if status, body := send(t, "DELETE", url+"/v1/mock", ""); status != 405 || !strings.Contains(body, `"method-not-allowed"`) {
		t.Errorf("DELETE /v1/mock: %d %s", status, body)
	}

	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d: %s", code, stderr.String())
	}
	log := stderr.String()
	for _, want := range []string{"publishes when asked", "curl -d '{\"type\":\"OrderPlaced\"}' " + url + "/v1/mock",
		"the payload built for OrderTagged (data.labels:", "give the message an example", "OrderShipped  mock-1 · valid"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
	if stdout.String() != "" {
		t.Errorf("stdout: %q", stdout.String())
	}
}

func between(s, before, after string) string {
	_, rest, ok := strings.Cut(s, before)
	if !ok {
		return ""
	}
	out, _, _ := strings.Cut(rest, after)
	return out
}

// Left to itself the mock goes round the contracts' messages, and posts
// each event to the consumer it was given as well.
func TestMockPublishesInTurnAndToAConsumer(t *testing.T) {
	var mu sync.Mutex
	var got []string
	consumer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Header.Get("Content-Type")+" "+string(body))
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer consumer.Close()

	url, _, stderr, wait := start(t, "mock", "--contracts", mockContracts, "--every", "100ms", "--to", consumer.URL+"/events", "--json")
	var body string
	eventually(t, "a round of the messages is queryable", func() bool {
		_, body = send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"id":"mock-4"`)
	})
	for _, want := range []string{
		`"id":"mock-1","type":"OrderPlaced","source":"evic-mock"`, `"id":"mock-2","type":"OrderShipped"`,
		`"id":"mock-3","type":"OrderTagged"`, `"valid":false`, `"id":"mock-4","type":"OrderPlaced"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the events lack %s: %s", want, body)
		}
	}
	// Asked for one as well, the answer says how the consumer took it.
	if _, body := send(t, "POST", url+"/v1/mock", `{"type":"OrderShipped"}`); !strings.Contains(body, `"to":{"url":"`+consumer.URL+`/events","status":202}`) {
		t.Errorf("the consumer's answer: %s", body)
	}
	mu.Lock()
	first := ""
	if len(got) > 0 {
		first = got[0]
	}
	mu.Unlock()
	if !strings.HasPrefix(first, `application/cloudevents+json {"data":{`) || !strings.Contains(first, `"id":"mock-1"`) || !strings.Contains(first, `"specversion":"1.0"`) {
		t.Errorf("the consumer was sent: %s", first)
	}

	// A consumer that goes away is reported, and the mock carries on.
	consumer.Close()
	eventually(t, "the failed delivery is logged", func() bool { return strings.Contains(stderr.String(), `"mock":"undelivered"`) })
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d", code)
	}
	for i, line := range strings.Split(strings.TrimSpace(stderr.String()), "\n") {
		if !strings.HasPrefix(line, "{") || !strings.HasSuffix(line, "}") {
			t.Errorf("line %d of the log is not JSON: %s", i+1, line)
		}
	}
	if !strings.Contains(stderr.String(), `{"mock":"invalid","types":["OrderTagged (data.labels:`) {
		t.Errorf("the log does not say which payload breaks its contract: %s", stderr.String())
	}
}

func TestMockUsage(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		code string
	}{
		"no contracts":               {[]string{"mock"}, "E102"},
		"contracts that are not":     {[]string{"mock", "--contracts", "nowhere"}, "E102"},
		"faster than it can":         {[]string{"mock", "--contracts", mockContracts, "--every", "5ms"}, "E101"},
		"a consumer with no address": {[]string{"mock", "--contracts", mockContracts, "--to", "localhost:8080"}, "E101"},
		"nowhere to keep an event":   {[]string{"mock", "--contracts", mockContracts, "--buffer", "0"}, "E101"},
		"an argument":                {[]string{"mock", "extra"}, "E101"},
	} {
		if code, _, stderr := run(t, append(tc.args, "--json")...); code != exitUsage || !strings.Contains(stderr, `"code":"`+tc.code+`"`) {
			t.Errorf("%s: exit %d %q, want 2 and %s", name, code, stderr, tc.code)
		}
	}
}
