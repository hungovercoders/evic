package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker/nats/natstest"
)

// onNATS starts a fake NATS server and clears the settings evic reads
// from the environment.
func onNATS(t *testing.T, c natstest.Config) *natstest.Server {
	t.Helper()
	s, err := natstest.Start(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	for _, name := range []string{"NATS_USER", "NATS_PASSWORD", "NATS_TOKEN", "NATS_CA"} {
		t.Setenv(name, "")
	}
	return s
}

func TestServeNATSCatchesFromTheSubject(t *testing.T) {
	nats := onNATS(t, natstest.Config{User: "evic", Password: "s3cret"})
	url, _, stderr, wait := start(t, "serve", "--nats", "nats://evic:s3cret@"+nats.Addr(), "--subject", "payments.>", "--subject", "refunds.*",
		"--contracts", filepath.Join("..", "contracts", "testdata"))
	if code, body := send(t, "GET", url+"/v1/health", ""); code != 200 || !strings.Contains(body, `"adapter":"nats"`) {
		t.Fatalf("health: %d %s", code, body)
	}
	if got := strings.Join(nats.Subjects(), " "); got != "payments.> refunds.*" {
		t.Errorf("subscribed to %q", got)
	}
	// There is a server, so there is nothing to deliver to.
	if code, body := send(t, "POST", url+"/v1/ingest", settled); code != 404 || !strings.Contains(body, `"not-found"`) {
		t.Errorf("ingest with --nats: %d %s", code, body)
	}

	// A CloudEvent keeps its own name, and is checked against its contract.
	nats.Publish("payments.settled", nil, settled)
	// A binary-mode CloudEvent: the headers name it.
	nats.Publish("payments.cancelled", map[string]string{"ce-specversion": "1.0", "ce-id": "e-2", "ce-type": "PaymentCancelled", "ce-source": "payments-api"}, `{"paymentId":"p-2"}`)
	// A message with no envelope is named after its subject.
	nats.Publish("refunds.issued", nil, `{"refundId":"r-1"}`)
	nats.Publish("orders.placed", nil, `{"orderId":"o-1"}`)

	var body string
	eventually(t, "the three events are queryable", func() bool {
		_, body = send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"count":3`)
	})
	for _, want := range []string{
		`"id":"e-1","type":"PaymentSettled","source":"payments-api"`, `"valid":true`,
		`"id":"e-2","type":"PaymentCancelled"`, `"valid":false`,
		`"type":"refunds.issued","source":""`, `"data":{"refundId":"r-1"},"valid":null`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the events lack %s: %s", want, body)
		}
	}
	if _, body := send(t, "GET", url+"/v1/events?type=refunds.issued&where=data.refundId:r-1", ""); !strings.Contains(body, `"count":1`) {
		t.Errorf("asking for the subject as the type: %s", body)
	}

	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d, want 0: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "(nats adapter)") || strings.Contains(stderr.String(), "s3cret") {
		t.Errorf("the log: %s", stderr.String())
	}
	eventually(t, "the subscriptions ended with evic", func() bool { return len(nats.Subjects()) == 0 })
}

func TestTailNATSPrintsJSONLines(t *testing.T) {
	nats := onNATS(t, natstest.Config{})
	_, stdout, stderr, wait := start(t, "tail", "--nats", nats.Addr())
	nats.Publish("payments.settled", nil, settled)
	eventually(t, "the event is printed", func() bool { return strings.HasSuffix(stdout.String(), "\n") })
	want := `{"id":"e-1","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1a","amount":10.5,"currency":"GBP"},"valid":null,"errors":[]}` + "\n"
	if got := stdout.String(); got != want {
		t.Errorf("tail printed\n%s\nwant\n%s", got, want)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d", code)
	}
	if !strings.Contains(stderr.String(), "tailing NATS > (nats adapter)") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestNATSUsage(t *testing.T) {
	nats := onNATS(t, natstest.Config{})
	pattern := filepath.Join(t.TempDir(), "pattern.json")
	_ = os.WriteFile(pattern, []byte(`{}`), 0o600)
	for name, args := range map[string][]string{
		"a subject with no server":      {"serve", "--subject", "payments.>"},
		"an address that is not one":    {"serve", "--nats", "http://localhost:4222"},
		"a subject that is not one":     {"serve", "--nats", nats.Addr(), "--subject", "payments..settled"},
		"a bus as well":                 {"serve", "--nats", nats.Addr(), "--bus", "payments"},
		"tail's bus as well":            {"tail", "payments", "--nats", nats.Addr()},
		"a pattern, which is a bus's":   {"serve", "--nats", nats.Addr(), "--pattern", pattern},
		"tail's subject with no server": {"tail", "--subject", "a"},
	} {
		if code, _, stderr := run(t, args...); code != exitUsage || !strings.HasPrefix(stderr, "evic: ") {
			t.Errorf("%s: exit %d %q, want 2 and a message", name, code, stderr)
		}
	}
	// An unreadable address is not echoed: it may hold a password.
	if _, _, stderr := run(t, "serve", "--nats", "nats://evic:s3cret%zz@localhost"); strings.Contains(stderr, "s3cret") {
		t.Errorf("the error carries the password: %s", stderr)
	}
}

// A server that refuses evic is a failure, not a mistake on the command
// line: E202, exit 1.
func TestNATSRefusalIsE202(t *testing.T) {
	nats := onNATS(t, natstest.Config{Token: "t0ken"})
	code, _, stderr := run(t, "serve", "--nats", nats.Addr(), "--addr", "127.0.0.1:0", "--json")
	if code != exitFailure || !strings.Contains(stderr, `"code":"E202"`) || !strings.Contains(stderr, "Authorization Violation") {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

// The server going away under a listening evic ends the run with E203.
func TestNATSConnectionLostIsE203(t *testing.T) {
	nats := onNATS(t, natstest.Config{})
	_, _, stderr, wait := start(t, "serve", "--nats", nats.Addr(), "--json")
	nats.Drop()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(stderr.String(), `"code":"E203"`) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if code := wait(); code != exitFailure || !strings.Contains(stderr.String(), `"code":"E203"`) {
		t.Errorf("exit %d, want 1 and E203:\n%s", code, stderr.String())
	}
}
