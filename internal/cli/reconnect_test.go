package cli

import (
	"strings"
	"testing"

	"github.com/hungovercoders/evic/internal/broker/kafka/kafkatest"
	"github.com/hungovercoders/evic/internal/broker/nats/natstest"
	"github.com/hungovercoders/evic/internal/broker/rabbitmq/rabbitmqtest"
)

// cursorOf takes the cursor from GET /v1/events.
func cursorOf(t *testing.T, url string) string {
	t.Helper()
	_, body := send(t, "GET", url+"/v1/events?type=none", "")
	_, rest, _ := strings.Cut(body, `"cursor":"`)
	cursor, _, ok := strings.Cut(rest, `"`)
	if !ok {
		t.Fatalf("no cursor in %s", body)
	}
	return cursor
}

// With --reconnect a NATS connection ending is not the end of the run:
// evic listens again, and says where it was away, so a question that
// spans the gap is not answered "nothing was published".
func TestReconnectNATSListensAgainAndReportsTheGap(t *testing.T) {
	nats := onNATS(t, natstest.Config{})
	url, _, stderr, wait := start(t, "serve", "--nats", nats.Addr(), "--subject", "payments.>", "--reconnect", "10s")
	before := cursorOf(t, url)
	nats.Publish("payments.settled", nil, settled)
	eventually(t, "the first event is heard", func() bool {
		_, body := send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"count":1`)
	})

	nats.Drop()
	eventually(t, "evic subscribes again", func() bool {
		code, _ := send(t, "GET", url+"/v1/health", "")
		return code == 200 && strings.Contains(stderr.String(), "listening again") && len(nats.Subjects()) == 1
	})
	if log := stderr.String(); !strings.Contains(log, "reconnecting") || !strings.Contains(log, "events published meanwhile were not heard") {
		t.Errorf("the log: %s", log)
	}

	nats.Publish("payments.settled", nil, settled)
	eventually(t, "an event after the gap is heard", func() bool {
		_, body := send(t, "GET", url+"/v1/events?since="+before, "")
		return strings.Contains(body, `"count":2`) && strings.Contains(body, `"gaps":[{"from":"`) && strings.Contains(body, `"to":"`)
	})
	// Asked across the gap, "nothing of this type" cannot be vouched for.
	if code, body := send(t, "GET", url+"/v1/events?type=PaymentFailed&absent=50ms&since="+before, ""); code != 503 || !strings.Contains(body, `"code":"gap"`) {
		t.Errorf("an absent window across the gap: %d %s", code, body)
	}
	// Asked from after it, it can.
	if code, body := send(t, "GET", url+"/v1/events?type=PaymentFailed&absent=50ms&since="+cursorOf(t, url), ""); code != 200 || !strings.Contains(body, `"held":true`) || strings.Contains(body, "gaps") {
		t.Errorf("an absent window after the gap: %d %s", code, body)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d: %s", code, stderr.String())
	}
}

// Kafka's offsets say where evic stopped, so it reads on from there:
// what was produced while it was away is heard, and there is no gap.
func TestReconnectKafkaMissesNothing(t *testing.T) {
	kafka := onKafka(t, kafkatest.Config{})
	url, _, stderr, wait := start(t, "serve", "--kafka", kafka.Addr(), "--topic", "payments", "--reconnect", "10s", "--json")
	before := cursorOf(t, url)
	kafka.Publish("payments", 0, `{"n":1}`)
	eventually(t, "the first message is heard", func() bool {
		_, body := send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"count":1`)
	})

	kafka.Move("payments")
	eventually(t, "evic notices the leader moved", func() bool { return strings.Contains(stderr.String(), `"reconnecting":true`) })
	if code, body := send(t, "GET", url+"/v1/health", ""); code != 503 || !strings.Contains(body, `"status":"reconnecting"`) {
		t.Errorf("health while away: %d %s", code, body)
	}
	if code, body := send(t, "GET", url+"/v1/events?type=none&absent=5s", ""); code != 503 || !strings.Contains(body, `"code":"gap"`) {
		t.Errorf("an absent window while away: %d %s", code, body)
	}
	kafka.Publish("payments", 1, `{"n":2}`)
	kafka.Settle("payments")
	eventually(t, "evic is reading again", func() bool {
		return strings.Contains(stderr.String(), `"missed":false`) && strings.Contains(stderr.String(), `"reconnected":true`)
	})

	kafka.Publish("payments", 0, `{"n":3}`)
	var body string
	eventually(t, "all three messages are heard, once each", func() bool {
		_, body = send(t, "GET", url+"/v1/events?since="+before, "")
		return strings.Contains(body, `"count":3`)
	})
	if strings.Contains(body, "gaps") {
		t.Errorf("a gap is reported although nothing was missed: %s", body)
	}
	if code, body := send(t, "GET", url+"/v1/events?type=none&absent=50ms&since="+before, ""); code != 200 || !strings.Contains(body, `"held":true`) {
		t.Errorf("an absent window across the reconnect: %d %s", code, body)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d: %s", code, stderr.String())
	}
}

// RabbitMQ's queue goes with the connection, so evic declares and binds
// another, and what was published in between is a gap.
func TestReconnectRabbitMQBindsANewQueue(t *testing.T) {
	rabbit := onRabbit(t, rabbitmqtest.Config{})
	_, stdout, stderr, wait := start(t, "tail", "--rabbitmq", "amqp://"+rabbit.Addr(), "--exchange", "payments", "--reconnect", "10s")
	rabbit.Drop()
	eventually(t, "evic binds again", func() bool {
		return strings.Contains(stderr.String(), "events published meanwhile were not heard") && len(rabbit.Bindings()) == 1
	})
	rabbit.Publish(rabbitmqtest.Message{Exchange: "payments", Key: "payment.settled", Body: settled})
	eventually(t, "the event is printed", func() bool { return strings.Contains(stdout.String(), `"id":"e-1"`) })
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d: %s", code, stderr.String())
	}
}

// A server that does not come back within --reconnect ends the run, as
// it would have without the flag.
func TestReconnectGivesUpWithE203(t *testing.T) {
	nats := onNATS(t, natstest.Config{})
	url, _, stderr, wait := start(t, "serve", "--nats", nats.Addr(), "--reconnect", "400ms", "--json")
	nats.Close()
	eventually(t, "evic gives up", func() bool { return strings.Contains(stderr.String(), `"code":"E203"`) })
	if !strings.Contains(stderr.String(), "did not bring it back") {
		t.Errorf("the error: %s", stderr.String())
	}
	_ = url
	if code := wait(); code != exitFailure {
		t.Errorf("exit %d, want 1", code)
	}
}

func TestReconnectUsage(t *testing.T) {
	nats := onNATS(t, natstest.Config{})
	for name, args := range map[string][]string{
		"deliveries over HTTP have no connection": {"serve", "--reconnect", "30s"},
		"nor has a bus":        {"tail", "payments", "--reconnect", "30s"},
		"less than no time":    {"serve", "--nats", nats.Addr(), "--reconnect", "-1s"},
		"not a length of time": {"serve", "--nats", nats.Addr(), "--reconnect", "soon"},
	} {
		if code, _, stderr := run(t, append(args, "--json")...); code != exitUsage || !strings.Contains(stderr, `"code":"E101"`) {
			t.Errorf("%s: exit %d %q, want 2 and E101", name, code, stderr)
		}
	}
}
