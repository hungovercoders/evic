package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker/kafka/kafkatest"
)

// onKafka starts a fake Kafka cluster and sets the settings evic reads
// from the environment.
func onKafka(t *testing.T, c kafkatest.Config) *kafkatest.Cluster {
	t.Helper()
	if c.Topics == nil {
		c.Topics = map[string]int{"payments": 2, "refunds": 1, "orders": 1}
	}
	k, err := kafkatest.Start(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(k.Close)
	t.Setenv("KAFKA_USERNAME", c.User)
	t.Setenv("KAFKA_PASSWORD", c.Password)
	t.Setenv("KAFKA_SASL_MECHANISM", c.Mechanism)
	t.Setenv("KAFKA_CA", "")
	return k
}

func TestServeKafkaCatchesFromTheTopics(t *testing.T) {
	kafka := onKafka(t, kafkatest.Config{User: "evic", Password: "s3cret", Mechanism: "SCRAM-SHA-256", Compression: "gzip"})
	kafka.Publish("payments", 0, `{"paymentId":"before evic listened"}`)
	url, _, stderr, wait := start(t, "serve", "--kafka", kafka.Addr(), "--topic", "payments", "--topic", "refunds",
		"--contracts", filepath.Join("..", "contracts", "testdata"))
	if code, body := send(t, "GET", url+"/v1/health", ""); code != 200 || !strings.Contains(body, `"adapter":"kafka"`) {
		t.Fatalf("health: %d %s", code, body)
	}
	// There is a cluster, so there is nothing to deliver to.
	if code, body := send(t, "POST", url+"/v1/ingest", settled); code != 404 || !strings.Contains(body, `"not-found"`) {
		t.Errorf("ingest with --kafka: %d %s", code, body)
	}

	// A CloudEvent keeps its own name, and is checked against its contract.
	kafka.Publish("payments", 1, settled)
	// A binary-mode CloudEvent: Kafka's ce_ headers name it.
	kafka.Publish("payments", 0, `{"paymentId":"p-2"}`, kafkatest.Header{Name: "ce_specversion", Value: "1.0"}, kafkatest.Header{Name: "ce_id", Value: "e-2"},
		kafkatest.Header{Name: "ce_type", Value: "PaymentCancelled"}, kafkatest.Header{Name: "ce_source", Value: "payments-api"})
	// A message with no envelope is named after its topic.
	kafka.Publish("refunds", 0, `{"refundId":"r-1"}`)
	kafka.Publish("orders", 0, `{"orderId":"o-1"}`)

	var body string
	eventually(t, "the three events are queryable", func() bool {
		_, body = send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"count":3`)
	})
	for _, want := range []string{
		`"id":"e-1","type":"PaymentSettled","source":"payments-api"`, `"valid":true`,
		`"id":"e-2","type":"PaymentCancelled"`, `"valid":false`,
		`"type":"refunds","source":""`, `"data":{"refundId":"r-1"},"valid":null`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the events lack %s: %s", want, body)
		}
	}
	if _, body := send(t, "GET", url+"/v1/events?type=refunds&where=data.refundId:r-1", ""); !strings.Contains(body, `"count":1`) {
		t.Errorf("asking for the topic as the type: %s", body)
	}

	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d, want 0: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "(kafka adapter)") || strings.Contains(stderr.String(), "s3cret") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestTailKafkaPrintsJSONLines(t *testing.T) {
	kafka := onKafka(t, kafkatest.Config{})
	_, stdout, stderr, wait := start(t, "tail", "--kafka", kafka.Addr(), "--topic", "payments")
	kafka.Publish("payments", 1, settled)
	eventually(t, "the event is printed", func() bool { return strings.HasSuffix(stdout.String(), "\n") })
	want := `{"id":"e-1","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1a","amount":10.5,"currency":"GBP"},"valid":null,"errors":[]}` + "\n"
	if got := stdout.String(); got != want {
		t.Errorf("tail printed\n%s\nwant\n%s", got, want)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d", code)
	}
	if !strings.Contains(stderr.String(), "tailing Kafka payments (kafka adapter)") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestKafkaUsage(t *testing.T) {
	kafka := onKafka(t, kafkatest.Config{})
	pattern := filepath.Join(t.TempDir(), "pattern.json")
	_ = os.WriteFile(pattern, []byte(`{}`), 0o600)
	for name, args := range map[string][]string{
		"a topic with no cluster":      {"serve", "--topic", "payments"},
		"a cluster with no topic":      {"serve", "--kafka", kafka.Addr()},
		"an address that is not one":   {"serve", "--kafka", "http://localhost:9092", "--topic", "payments"},
		"a topic that is not one":      {"serve", "--kafka", kafka.Addr(), "--topic", "pay ments"},
		"a bus as well":                {"serve", "--kafka", kafka.Addr(), "--topic", "payments", "--bus", "payments"},
		"NATS as well":                 {"serve", "--kafka", kafka.Addr(), "--topic", "payments", "--nats", "localhost"},
		"tail's bus as well":           {"tail", "payments", "--kafka", kafka.Addr(), "--topic", "payments"},
		"a subject, which is NATS's":   {"serve", "--kafka", kafka.Addr(), "--topic", "payments", "--subject", "a"},
		"a pattern, which is a bus's":  {"serve", "--kafka", kafka.Addr(), "--topic", "payments", "--pattern", pattern},
		"tail's topic with no cluster": {"tail", "--topic", "a"},
	} {
		if code, _, stderr := run(t, args...); code != exitUsage || !strings.HasPrefix(stderr, "evic: ") {
			t.Errorf("%s: exit %d %q, want 2 and a message", name, code, stderr)
		}
	}
}

// A cluster that refuses evic, or has no such topic, is a failure, not
// a mistake on the command line: E202, exit 1.
func TestKafkaRefusalIsE202(t *testing.T) {
	kafka := onKafka(t, kafkatest.Config{User: "evic", Password: "s3cret"})
	t.Setenv("KAFKA_PASSWORD", "wrong")
	code, _, stderr := run(t, "serve", "--kafka", kafka.Addr(), "--topic", "payments", "--addr", "127.0.0.1:0", "--json")
	if code != exitFailure || !strings.Contains(stderr, `"code":"E202"`) || !strings.Contains(stderr, "refused the username and password") {
		t.Errorf("exit %d: %s", code, stderr)
	}
	t.Setenv("KAFKA_PASSWORD", "s3cret")
	code, _, stderr = run(t, "serve", "--kafka", kafka.Addr(), "--topic", "nosuch", "--addr", "127.0.0.1:0", "--json")
	if code != exitFailure || !strings.Contains(stderr, `"code":"E202"`) || !strings.Contains(stderr, "does not exist") {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

// A broker going away under a listening evic ends the run with E203.
func TestKafkaConnectionLostIsE203(t *testing.T) {
	kafka := onKafka(t, kafkatest.Config{})
	_, _, stderr, wait := start(t, "serve", "--kafka", kafka.Addr(), "--topic", "payments", "--json")
	kafka.Drop()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(stderr.String(), `"code":"E203"`) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if code := wait(); code != exitFailure || !strings.Contains(stderr.String(), `"code":"E203"`) {
		t.Errorf("exit %d, want 1 and E203:\n%s", code, stderr.String())
	}
}
