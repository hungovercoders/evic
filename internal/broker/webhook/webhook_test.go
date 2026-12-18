package webhook

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

// The adapter is used through the interface everywhere else.
var _ broker.Adapter = (*Adapter)(nil)

const event = `{"specversion":"1.0","type":"A","source":"s","data":{"n":1}}`

func post(t *testing.T, a *Adapter, body string, headers map[string]string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/ingest", strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec.Code
}

func TestDeliveriesReachReceive(t *testing.T) {
	a := New()
	if err := a.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	if code := post(t, a, event, nil); code != http.StatusAccepted {
		t.Fatalf("one event: %d", code)
	}
	if code := post(t, a, "["+event+","+event+"]", nil); code != http.StatusAccepted {
		t.Fatalf("a batch: %d", code)
	}
	binary := map[string]string{"Ce-Specversion": "1.0", "Ce-Type": "B", "Ce-Source": "s"}
	if code := post(t, a, `[1,2]`, binary); code != http.StatusAccepted {
		t.Fatalf("a binary CloudEvent whose payload is an array: %d", code)
	}
	msgs, err := a.Receive(context.Background())
	if err != nil || len(msgs) != 4 {
		t.Fatalf("Receive: %d messages, %v; want 4", len(msgs), err)
	}
	if got := msgs[3].Attributes["ce-type"]; got != "B" || string(msgs[3].Body) != `[1,2]` {
		t.Errorf("the binary event arrived as %q %s", got, msgs[3].Body)
	}
	if msgs[0].Received.IsZero() {
		t.Error("Received is not set")
	}
}

func TestReceiveWaits(t *testing.T) {
	a := New()
	go func() {
		time.Sleep(30 * time.Millisecond)
		post(t, a, event, nil)
	}()
	msgs, err := a.Receive(context.Background())
	if err != nil || len(msgs) != 1 {
		t.Fatalf("Receive: %v %v", msgs, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := a.Receive(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("an empty queue: %v, want the context's error", err)
	}
}

func TestRefusals(t *testing.T) {
	a := New()
	for name, body := range map[string]string{
		"an empty body":      "",
		"not JSON":           "hello",
		"an empty batch":     "[]",
		"a broken batch":     "[{]",
		"an unknown shape":   `{"type":"A"}`,
		"a bad batch member": "[" + event + `,{"nope":1}]`,
	} {
		if code := post(t, a, body, nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code := post(t, a, strings.Repeat("x", MaxBody+1), nil); code != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized body: %d, want 413", code)
	}
	if err := a.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(context.Background()); err != nil {
		t.Errorf("Close is not idempotent: %v", err)
	}
	if code := post(t, a, event, nil); code != http.StatusServiceUnavailable {
		t.Errorf("after Close: %d, want 503", code)
	}
}

// A sender faster than evic reads is told to wait, not queued without
// end.
func TestAFullQueueSaysSo(t *testing.T) {
	a := New()
	big := `{"specversion":"1.0","type":"A","source":"s","data":"` + strings.Repeat("x", MaxBody-200) + `"}`
	full := 0
	for range MaxQueued/MaxBody + 4 {
		switch post(t, a, big, nil) {
		case http.StatusAccepted:
		case http.StatusServiceUnavailable:
			full++
		default:
			t.Fatal("neither accepted nor told to wait")
		}
	}
	if full == 0 {
		t.Error("the queue never filled")
	}
	if _, err := a.Receive(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := post(t, a, event, nil); got != http.StatusAccepted {
		t.Errorf("after Receive: %d", got)
	}
}
