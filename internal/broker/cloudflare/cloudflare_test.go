package cloudflare

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/cloudflare/cloudflaretest"
)

// on starts the stand-in and an adapter set to it.
func on(t *testing.T, queue string, queues ...cloudflaretest.Queue) (*cloudflaretest.Server, *Adapter) {
	t.Helper()
	api := cloudflaretest.Start(queues...)
	t.Cleanup(api.Close)
	a, err := New(Options{Queue: queue, Getenv: env(api.URL)})
	if err != nil {
		t.Fatal(err)
	}
	a.idle, a.pause = time.Millisecond, time.Millisecond
	return api, a
}

func env(base string) func(string) string {
	return func(name string) string {
		return map[string]string{
			"CLOUDFLARE_ACCOUNT_ID": cloudflaretest.Account, "CLOUDFLARE_API_TOKEN": cloudflaretest.Token, "CLOUDFLARE_API_BASE_URL": base,
		}[name]
	}
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestReceiveDecodesAndAcknowledges(t *testing.T) {
	api, a := on(t, "payments", cloudflaretest.Queue{Name: "other", Consumer: "worker"}, cloudflaretest.Queue{Name: "payments", Consumer: "http_pull"})
	if err := a.Open(ctx(t)); err != nil {
		t.Fatal(err)
	}
	api.Send("payments", "json", `{"paymentId":"p-1"}`)
	api.Send("payments", "text", "plain words")
	api.Send("payments", "bytes", "\x00\x01")
	api.Send("payments", "v8", "\xff\x0fo")
	msgs, err := a.Receive(ctx(t))
	if err != nil || len(msgs) != 4 {
		t.Fatalf("Receive: %d messages, %v", len(msgs), err)
	}
	for i, want := range []string{`{"paymentId":"p-1"}`, "plain words", "\x00\x01"} {
		if string(msgs[i].Body) != want {
			t.Errorf("message %d: %q, want %q", i, msgs[i].Body, want)
		}
	}
	// A v8 body is handed on as it came: nothing here can read it.
	if string(msgs[3].Body) != "/w9v" {
		t.Errorf("the v8 message: %q", msgs[3].Body)
	}
	if got := msgs[0].Attributes; got[broker.AttrSubject] != "payments" || got["cf-content-type"] != "json" {
		t.Errorf("attributes: %v", got)
	}
	if _, acked := api.Counts(); acked != 4 {
		t.Errorf("acknowledged %d of 4", acked)
	}
	if !strings.Contains(a.Caution(), "takes each message off the queue payments") {
		t.Errorf("caution: %s", a.Caution())
	}
}

func TestReceiveWaitsOnAnEmptyQueueAndStopsWithItsContext(t *testing.T) {
	api, a := on(t, "payments", cloudflaretest.Queue{Name: "payments", Consumer: "http_pull"})
	if err := a.Open(ctx(t)); err != nil {
		t.Fatal(err)
	}
	c, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := a.Receive(c); done <- err }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if pulls, _ := api.Counts(); pulls >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the empty queue was not pulled again")
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("Receive after cancel: %v", err)
	}
}

func TestOpenByID(t *testing.T) {
	_, a := on(t, cloudflaretest.ID(0), cloudflaretest.Queue{Name: "payments", Consumer: "http_pull"})
	if err := a.Open(ctx(t)); err != nil || a.name != "payments" {
		t.Errorf("Open by ID: %v, name %q", err, a.name)
	}
}

func TestOpenRefusesAQueueItShouldNotPull(t *testing.T) {
	for queue, want := range map[string]string{
		"worked":  "consumed by the Worker worked-consumer",
		"idle":    "wrangler queues consumer http add idle",
		"missing": "no queue named missing",
	} {
		api, a := on(t, queue, cloudflaretest.Queue{Name: "worked", Consumer: "worker"}, cloudflaretest.Queue{Name: "idle"})
		err := a.Open(ctx(t))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", queue, err, want)
		}
		if pulls, _ := api.Counts(); pulls != 0 {
			t.Errorf("%s: the queue was pulled", queue)
		}
		if _, err := a.Receive(ctx(t)); err == nil {
			t.Errorf("%s: Receive on an adapter that did not open", queue)
		}
	}
}

func TestARefusedTokenEndsAtOnceAndIsNotRepeated(t *testing.T) {
	api := cloudflaretest.Start(cloudflaretest.Queue{Name: "payments", Consumer: "http_pull"})
	defer api.Close()
	a, err := New(Options{Queue: "payments", Getenv: func(name string) string {
		if name == "CLOUDFLARE_API_TOKEN" {
			return "wrong-s3cret"
		}
		return env(api.URL)(name)
	}})
	if err != nil {
		t.Fatal(err)
	}
	err = a.Open(ctx(t))
	if err == nil || !strings.Contains(err.Error(), "refused the token (HTTP 403: Authentication error)") || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("Open: %v", err)
	}
}

func TestReceiveRetriesAFaultAndEndsOnThree(t *testing.T) {
	api, a := on(t, "payments", cloudflaretest.Queue{Name: "payments", Consumer: "http_pull"})
	if err := a.Open(ctx(t)); err != nil {
		t.Fatal(err)
	}
	faults := 2
	api.Fail = func(_, path string) (int, string) {
		if strings.HasSuffix(path, "/pull") && faults > 0 {
			faults--
			return http.StatusBadGateway, "<html>bad gateway</html>"
		}
		return 0, ""
	}
	api.Send("payments", "json", `{}`)
	if msgs, err := a.Receive(ctx(t)); err != nil || len(msgs) != 1 {
		t.Fatalf("after two faults: %d, %v", len(msgs), err)
	}
	api.Fail = func(string, string) (int, string) { return http.StatusBadGateway, "" }
	if _, err := a.Receive(ctx(t)); err == nil || !strings.Contains(err.Error(), "pulling the queue: Cloudflare answered HTTP 502") {
		t.Errorf("three faults: %v", err)
	}
}

func TestMessagesAreHandedOnWhenTheAcknowledgementFails(t *testing.T) {
	api, a := on(t, "payments", cloudflaretest.Queue{Name: "payments", Consumer: "http_pull"})
	if err := a.Open(ctx(t)); err != nil {
		t.Fatal(err)
	}
	api.Fail = func(_, path string) (int, string) {
		if strings.HasSuffix(path, "/ack") {
			return http.StatusInternalServerError, ""
		}
		return 0, ""
	}
	for i := 0; i < 3; i++ {
		api.Send("payments", "json", `{}`)
		if msgs, err := a.Receive(ctx(t)); err != nil || len(msgs) != 1 {
			t.Fatalf("pull %d: %d, %v", i, len(msgs), err)
		}
	}
	if _, err := a.Receive(ctx(t)); err == nil || !strings.Contains(err.Error(), "acknowledging messages") {
		t.Errorf("after three failed acknowledgements: %v", err)
	}
}

func TestNewRefusesWhatItCannotUse(t *testing.T) {
	good := map[string]string{"CLOUDFLARE_ACCOUNT_ID": cloudflaretest.Account, "CLOUDFLARE_API_TOKEN": "t"}
	for _, c := range []struct {
		queue, name, value, want string
	}{
		{"payments", "CLOUDFLARE_ACCOUNT_ID", "", "set CLOUDFLARE_ACCOUNT_ID"},
		{"payments", "CLOUDFLARE_ACCOUNT_ID", "../zones", "not an account ID"},
		{"payments", "CLOUDFLARE_API_TOKEN", "", "set CLOUDFLARE_API_TOKEN"},
		{"payments", "CLOUDFLARE_API_TOKEN", "a\r\nX-Evil: 1", "not a token"},
		{"payments", "CLOUDFLARE_API_BASE_URL", "http://api.example.com/client/v4", "unencrypted"},
		{"payments", "CLOUDFLARE_API_BASE_URL", "ftp://localhost", "not an address"},
		{"pay/ments", "", "", "not a queue's name or ID"},
		{"", "", "", "not a queue's name or ID"},
	} {
		_, err := New(Options{Queue: c.queue, Getenv: func(name string) string {
			if name == c.name {
				return c.value
			}
			return good[name]
		}})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s=%q queue %q: %v, want %q", c.name, c.value, c.queue, err, c.want)
		}
	}
	if a, err := New(Options{Queue: "payments", Getenv: func(name string) string { return good[name] }}); err != nil || a.base != PublicAPI {
		t.Errorf("the public API by default: %v", err)
	}
}

// What answers may not be Cloudflare: a redirect is not followed with
// the token, an answer without end is not read to its end, and an ID
// that would change the path is not used.
func TestHostileAnswers(t *testing.T) {
	var elsewhere int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	for name, handler := range map[string]http.HandlerFunc{
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		},
		"endless": func(w http.ResponseWriter, _ *http.Request) {
			chunk := []byte(strings.Repeat("a", 1<<20))
			for i := 0; i < 40; i++ {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
		},
		"not JSON": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) },
		"a path for an ID": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"success":true,"result":[{"queue_id":"../../zones","queue_name":"payments","consumers":[{"type":"http_pull"}]}]}`))
		},
	} {
		srv := httptest.NewServer(handler)
		a, err := New(Options{Queue: "payments", Getenv: env(srv.URL)})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Open(ctx(t)); err == nil {
			t.Errorf("%s: Open succeeded", name)
		}
		srv.Close()
	}
	if elsewhere != 0 {
		t.Error("the redirect was followed")
	}
}
