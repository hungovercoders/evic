package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker/rabbitmq/rabbitmqtest"
)

// onRabbit starts a fake RabbitMQ broker and clears the settings evic
// reads from the environment.
func onRabbit(t *testing.T, c rabbitmqtest.Config) *rabbitmqtest.Server {
	t.Helper()
	if c.Exchanges == nil {
		c.Exchanges = []string{"payments", "refunds"}
	}
	r, err := rabbitmqtest.Start(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	t.Setenv("RABBITMQ_USER", "")
	t.Setenv("RABBITMQ_PASSWORD", "")
	t.Setenv("RABBITMQ_CA", "")
	return r
}

func TestServeRabbitMQCatchesWhatItsQueueIsBoundTo(t *testing.T) {
	rabbit := onRabbit(t, rabbitmqtest.Config{User: "evic", Password: "s3cret", Chunk: 16})
	url, _, stderr, wait := start(t, "serve", "--rabbitmq", "amqp://evic:s3cret@"+rabbit.Addr(), "--exchange", "payments", "--exchange", "refunds",
		"--routing-key", "payment.*", "--routing-key", "refund.#", "--contracts", filepath.Join("..", "contracts", "testdata"))
	if code, body := send(t, "GET", url+"/v1/health", ""); code != 200 || !strings.Contains(body, `"adapter":"rabbitmq"`) {
		t.Fatalf("health: %d %s", code, body)
	}
	// There is a broker, so there is nothing to deliver to.
	if code, body := send(t, "POST", url+"/v1/ingest", settled); code != 404 || !strings.Contains(body, `"not-found"`) {
		t.Errorf("ingest with --rabbitmq: %d %s", code, body)
	}

	// A CloudEvent keeps its own name, and is checked against its contract.
	rabbit.Publish(rabbitmqtest.Message{Exchange: "payments", Key: "payment.settled", Body: settled})
	// A binary-mode CloudEvent: its headers name it.
	rabbit.Publish(rabbitmqtest.Message{Exchange: "payments", Key: "payment.cancelled", Body: `{"paymentId":"p-2"}`,
		Headers: map[string]string{"cloudEvents:specversion": "1.0", "cloudEvents:id": "e-2", "cloudEvents:type": "PaymentCancelled", "cloudEvents:source": "payments-api"}})
	// A message with no envelope is named after its routing key.
	rabbit.Publish(rabbitmqtest.Message{Exchange: "refunds", Key: "refund.made.eu", Body: `{"refundId":"r-1"}`})
	// No binding matches this one.
	rabbit.Publish(rabbitmqtest.Message{Exchange: "payments", Key: "order.placed", Body: `{"orderId":"o-1"}`})

	var body string
	eventually(t, "the three events are queryable", func() bool {
		_, body = send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"count":3`)
	})
	for _, want := range []string{
		`"id":"e-1","type":"PaymentSettled","source":"payments-api"`, `"valid":true`,
		`"id":"e-2","type":"PaymentCancelled"`, `"valid":false`,
		`"type":"refund.made.eu","source":""`, `"data":{"refundId":"r-1"},"valid":null`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the events lack %s: %s", want, body)
		}
	}
	if _, body := send(t, "GET", url+"/v1/events?type=refund.made.eu&where=data.refundId:r-1", ""); !strings.Contains(body, `"count":1`) {
		t.Errorf("asking for the routing key as the type: %s", body)
	}

	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d, want 0: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "(rabbitmq adapter)") || strings.Contains(stderr.String(), "s3cret") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestTailRabbitMQPrintsJSONLines(t *testing.T) {
	rabbit := onRabbit(t, rabbitmqtest.Config{})
	_, stdout, stderr, wait := start(t, "tail", "--rabbitmq", "amqp://evic:s3cret@"+rabbit.Addr(), "--exchange", "payments")
	rabbit.Publish(rabbitmqtest.Message{Exchange: "payments", Key: "payment.settled", Body: settled})
	eventually(t, "the event is printed", func() bool { return strings.HasSuffix(stdout.String(), "\n") })
	want := `{"id":"e-1","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1a","amount":10.5,"currency":"GBP"},"valid":null,"errors":[]}` + "\n"
	if got := stdout.String(); got != want {
		t.Errorf("tail printed\n%s\nwant\n%s", got, want)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d", code)
	}
	if !strings.Contains(stderr.String(), "tailing RabbitMQ payments (rabbitmq adapter)") || strings.Contains(stderr.String(), "s3cret") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestRabbitMQUsage(t *testing.T) {
	rabbit := onRabbit(t, rabbitmqtest.Config{})
	pattern := filepath.Join(t.TempDir(), "pattern.json")
	_ = os.WriteFile(pattern, []byte(`{}`), 0o600)
	for name, args := range map[string][]string{
		"an exchange with no broker":     {"serve", "--exchange", "payments"},
		"a routing key with no broker":   {"serve", "--routing-key", "a.#"},
		"a broker with no exchange":      {"serve", "--rabbitmq", rabbit.Addr()},
		"an address that is not one":     {"serve", "--rabbitmq", "http://localhost:5672", "--exchange", "payments"},
		"the default exchange":           {"serve", "--rabbitmq", rabbit.Addr(), "--exchange", ""},
		"a bus as well":                  {"serve", "--rabbitmq", rabbit.Addr(), "--exchange", "payments", "--bus", "payments"},
		"NATS as well":                   {"serve", "--rabbitmq", rabbit.Addr(), "--exchange", "payments", "--nats", "localhost"},
		"Kafka as well":                  {"serve", "--rabbitmq", rabbit.Addr(), "--exchange", "payments", "--kafka", "localhost", "--topic", "a"},
		"tail's bus as well":             {"tail", "payments", "--rabbitmq", rabbit.Addr(), "--exchange", "payments"},
		"a subject, which is NATS's":     {"serve", "--rabbitmq", rabbit.Addr(), "--exchange", "payments", "--subject", "a"},
		"a topic, which is Kafka's":      {"serve", "--rabbitmq", rabbit.Addr(), "--exchange", "payments", "--topic", "a"},
		"a pattern, which is a bus's":    {"serve", "--rabbitmq", rabbit.Addr(), "--exchange", "payments", "--pattern", pattern},
		"tail's exchange with no broker": {"tail", "--exchange", "a"},
	} {
		if code, _, stderr := run(t, args...); code != exitUsage || !strings.HasPrefix(stderr, "evic: ") {
			t.Errorf("%s: exit %d %q, want 2 and a message", name, code, stderr)
		}
	}
}

// A broker that refuses evic, or has no such exchange, is a failure, not
// a mistake on the command line: E202, exit 1.
func TestRabbitMQRefusalIsE202(t *testing.T) {
	rabbit := onRabbit(t, rabbitmqtest.Config{User: "evic", Password: "s3cret"})
	t.Setenv("RABBITMQ_USER", "evic")
	t.Setenv("RABBITMQ_PASSWORD", "wrong")
	code, _, stderr := run(t, "serve", "--rabbitmq", rabbit.Addr(), "--exchange", "payments", "--addr", "127.0.0.1:0", "--json")
	if code != exitFailure || !strings.Contains(stderr, `"code":"E202"`) || !strings.Contains(stderr, "ACCESS_REFUSED") {
		t.Errorf("exit %d: %s", code, stderr)
	}
	t.Setenv("RABBITMQ_PASSWORD", "s3cret")
	code, _, stderr = run(t, "serve", "--rabbitmq", rabbit.Addr(), "--exchange", "nosuch", "--addr", "127.0.0.1:0", "--json")
	if code != exitFailure || !strings.Contains(stderr, `"code":"E202"`) || !strings.Contains(stderr, "no exchange 'nosuch'") {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

// A broker going away under a listening evic ends the run with E203.
func TestRabbitMQConnectionLostIsE203(t *testing.T) {
	rabbit := onRabbit(t, rabbitmqtest.Config{})
	_, _, stderr, wait := start(t, "serve", "--rabbitmq", rabbit.Addr(), "--exchange", "payments", "--json")
	rabbit.Drop()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(stderr.String(), `"code":"E203"`) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if code := wait(); code != exitFailure || !strings.Contains(stderr.String(), `"code":"E203"`) {
		t.Errorf("exit %d, want 1 and E203:\n%s", code, stderr.String())
	}
}
