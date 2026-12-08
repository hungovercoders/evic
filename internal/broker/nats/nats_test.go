package nats

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/nats/natstest"
)

func noEnv(string) string { return "" }

func server(t *testing.T, c natstest.Config) *natstest.Server {
	t.Helper()
	s, err := natstest.Start(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func open(t *testing.T, o Options) *Adapter {
	t.Helper()
	if o.Env == nil {
		o.Env = noEnv
	}
	a, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.Open(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(context.Background()) })
	return a
}

func receive(t *testing.T, a *Adapter) []broker.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	msgs, err := a.Receive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return msgs
}

// Open returns only once the subscriptions are in place, so a message
// published the moment it returns is caught.
func TestOpenSubscribesBeforeItReturns(t *testing.T) {
	s := server(t, natstest.Config{})
	a := open(t, Options{URL: "nats://" + s.Addr(), Subjects: []string{"payments.>", "refunds.*"}})
	if got := strings.Join(s.Subjects(), " "); got != "payments.> refunds.*" {
		t.Fatalf("subscribed to %q", got)
	}
	if s.Publish("orders.placed", nil, `{}`) != 0 {
		t.Error("a subject nobody asked for was delivered")
	}
	s.Publish("payments.settled", nil, `{"paymentId":"p-1"}`)
	msgs := receive(t, a)
	if len(msgs) != 1 || string(msgs[0].Body) != `{"paymentId":"p-1"}` || msgs[0].Attributes[broker.AttrSubject] != "payments.settled" {
		t.Errorf("got %+v", msgs)
	}
	if msgs[0].Received.IsZero() {
		t.Error("no time of receipt")
	}
}

func TestHeadersBecomeAttributes(t *testing.T) {
	s := server(t, natstest.Config{})
	a := open(t, Options{URL: s.Addr()}) // a bare host:port, and every subject
	if got := s.Subjects(); len(got) != 1 || got[0] != ">" {
		t.Fatalf("subscribed to %v, want everything", got)
	}
	s.Publish("payments.settled", map[string]string{"Ce-Specversion": "1.0", "ce-type": "PaymentSettled", "evic-subject": "forged"}, `{"paymentId":"p-2"}`)
	s.Publish("empty", map[string]string{"X": "y"}, "")
	var msgs []broker.Message
	for len(msgs) < 2 {
		msgs = append(msgs, receive(t, a)...)
	}
	attrs := msgs[0].Attributes
	if attrs["ce-specversion"] != "1.0" || attrs["ce-type"] != "PaymentSettled" || string(msgs[0].Body) != `{"paymentId":"p-2"}` {
		t.Errorf("got %+v", msgs[0])
	}
	if attrs[broker.AttrSubject] != "payments.settled" {
		t.Errorf("a header replaced the subject: %q", attrs[broker.AttrSubject])
	}
	if len(msgs[1].Body) != 0 || msgs[1].Attributes["x"] != "y" {
		t.Errorf("the message with no body: %+v", msgs[1])
	}
}

func TestCredentials(t *testing.T) {
	s := server(t, natstest.Config{User: "evic", Password: "s3cret"})
	open(t, Options{URL: "nats://evic:s3cret@" + s.Addr()})
	open(t, Options{URL: "nats://" + s.Addr(), Env: func(name string) string {
		return map[string]string{"NATS_USER": "evic", "NATS_PASSWORD": "s3cret"}[name]
	}})

	wrong, err := New(Options{URL: "nats://evic:nope@" + s.Addr(), Env: noEnv})
	if err != nil {
		t.Fatal(err)
	}
	err = wrong.Open(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Authorization Violation") {
		t.Errorf("the wrong password: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "nope") {
		t.Errorf("the error carries the password: %v", err)
	}

	token := server(t, natstest.Config{Token: "t0ken"})
	open(t, Options{URL: "nats://t0ken@" + token.Addr()})
}

// A subscription the server refuses would hear nothing, so it fails Open.
func TestRefusedSubscriptionFailsOpen(t *testing.T) {
	s := server(t, natstest.Config{Refuse: "Permissions Violation for Subscription to \"payments.>\""})
	a, _ := New(Options{URL: s.Addr(), Subjects: []string{"payments.>"}, Env: noEnv})
	err := a.Open(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Permissions Violation") {
		t.Errorf("got %v", err)
	}
}

func TestOpenFailures(t *testing.T) {
	// Nothing listening.
	s := server(t, natstest.Config{})
	addr := s.Addr()
	s.Close()
	a, _ := New(Options{URL: addr, Env: noEnv})
	if err := a.Open(context.Background()); err == nil {
		t.Error("Open succeeded with nothing listening")
	}
	if err := a.Close(context.Background()); err != nil {
		t.Errorf("Close after a failed Open: %v", err)
	}

	// TLS asked of a server that has none.
	plain := server(t, natstest.Config{})
	b, _ := New(Options{URL: "tls://" + plain.Addr(), Env: noEnv})
	if err := b.Open(context.Background()); err == nil || !strings.Contains(err.Error(), "does not offer TLS") {
		t.Errorf("tls:// against a plain server: %v", err)
	}

	// Interrupted before the server answers.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, _ := New(Options{URL: plain.Addr(), Env: noEnv})
	if err := c.Open(ctx); err == nil {
		t.Error("Open succeeded on a cancelled context")
	}
}

// The server going away ends the run: what arrived first is handed over,
// then the error.
func TestConnectionLostIsFatal(t *testing.T) {
	s := server(t, natstest.Config{})
	a := open(t, Options{URL: s.Addr()})
	s.Publish("a", nil, "1")
	time.Sleep(50 * time.Millisecond)
	s.Drop()
	<-a.done
	if msgs := receive(t, a); len(msgs) != 1 {
		t.Fatalf("got %d messages before the end, want 1", len(msgs))
	}
	if _, err := a.Receive(context.Background()); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("got %v", err)
	}
}

func TestReceiveEndsWithItsContext(t *testing.T) {
	a := open(t, Options{URL: server(t, natstest.Config{}).Addr()})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := a.Receive(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
	if err := a.Close(context.Background()); err != nil {
		t.Error(err)
	}
	if err := a.Close(context.Background()); err != nil {
		t.Errorf("a second Close: %v", err)
	}
}

func TestNewChecksItsOptions(t *testing.T) {
	for _, url := range []string{"", "http://localhost:4222", "nats://", "nats://host/path", "nats://user:p%zz@host"} {
		if _, err := New(Options{URL: url, Env: noEnv}); err == nil {
			t.Errorf("New took the address %q", url)
		} else if strings.Contains(err.Error(), "p%zz") {
			t.Errorf("the error echoes the address: %v", err)
		}
	}
	for _, subject := range []string{"", "a b", "a..b", ".a", "a.", ">.a", "a.b*", "a.>b"} {
		if _, err := New(Options{URL: "localhost", Subjects: []string{subject}, Env: noEnv}); err == nil {
			t.Errorf("New took the subject %q", subject)
		}
	}
	a, err := New(Options{URL: "tls://demo.example", Subjects: []string{"a.*.c", "a.>", "*", ">"}, Env: noEnv})
	if err != nil || a.port != "4222" || !a.secure || a.Name() != "nats" {
		t.Errorf("got %+v, %v", a, err)
	}

	missing := func(name string) string {
		return map[string]string{"NATS_CA": filepath.Join(t.TempDir(), "none.pem")}[name]
	}
	if _, err := New(Options{URL: "localhost", Env: missing}); err == nil || !strings.Contains(err.Error(), "NATS_CA") {
		t.Errorf("a CA file that is not there: %v", err)
	}
	empty := filepath.Join(t.TempDir(), "empty.pem")
	_ = os.WriteFile(empty, []byte("not a certificate"), 0o600)
	if _, err := New(Options{URL: "localhost", Env: func(string) string { return empty }}); err == nil {
		t.Error("a CA file with no certificate was taken")
	}
}

func TestReadMessageRefusesWhatItCannotRead(t *testing.T) {
	for _, tc := range []struct {
		headers bool
		args    string
	}{
		{false, "subject"},
		{false, "subject 1 nine"},
		{false, "subject 1 99999999"},
		{false, "subject 1 -1"},
		{true, "subject 1 5"},
		{true, "subject 1 9 5"},
		{false, "subject 1 reply extra 5"},
	} {
		br := bufio.NewReader(strings.NewReader("hello\r\n"))
		if _, err := readMessage(br, tc.headers, tc.args, 1<<20); err == nil {
			t.Errorf("readMessage took %q", tc.args)
		}
	}
	// A reply subject is allowed, and ignored.
	br := bufio.NewReader(strings.NewReader("hello\r\n"))
	m, err := readMessage(br, false, "subject 1 _INBOX.1 5", 1<<20)
	if err != nil || string(m.Body) != "hello" {
		t.Errorf("got %+v, %v", m, err)
	}
	// A message cut short.
	br = bufio.NewReader(strings.NewReader("he"))
	if _, err := readMessage(br, false, "subject 1 5", 1<<20); err == nil {
		t.Error("a message cut short was taken")
	}
}

func TestMatches(t *testing.T) {
	for _, tc := range []struct {
		pattern, subject string
		want             bool
	}{
		{">", "a", true}, {">", "a.b", true}, {"a.>", "a", false}, {"a.>", "a.b.c", true},
		{"a.*", "a.b", true}, {"a.*", "a.b.c", false}, {"a.b", "a.b", true}, {"a.b", "a.c", false}, {"*", "a", true},
	} {
		if got := natstest.Matches(tc.pattern, tc.subject); got != tc.want {
			t.Errorf("Matches(%q, %q) = %v", tc.pattern, tc.subject, got)
		}
	}
}
