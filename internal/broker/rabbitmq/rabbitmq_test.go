package rabbitmq

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/rabbitmq/rabbitmqtest"
)

func noEnv(string) string { return "" }

// listen starts a fake broker and an adapter open on it.
func listen(t *testing.T, c rabbitmqtest.Config, o Options) (*rabbitmqtest.Server, *Adapter) {
	t.Helper()
	srv, a := closed(t, c, o)
	if err := a.Open(context.Background()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = a.Close(context.Background()) })
	return srv, a
}

// closed starts a fake broker and an adapter that has not connected.
func closed(t *testing.T, c rabbitmqtest.Config, o Options) (*rabbitmqtest.Server, *Adapter) {
	t.Helper()
	srv, err := rabbitmqtest.Start(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	if o.URL == "" {
		o.URL = "amqp://" + srv.Addr()
	} else {
		o.URL = strings.Replace(o.URL, "HOST", srv.Addr(), 1)
	}
	if o.Env == nil {
		o.Env = noEnv
	}
	a, err := New(o)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return srv, a
}

func receive(t *testing.T, a *Adapter, n int) []broker.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out []broker.Message
	for len(out) < n {
		msgs, err := a.Receive(ctx)
		if err != nil {
			t.Fatalf("Receive after %d of %d: %v", len(out), n, err)
		}
		out = append(out, msgs...)
	}
	return out
}

func TestCatchesWhatItsBindingsMatch(t *testing.T) {
	srv, a := listen(t, rabbitmqtest.Config{Exchanges: []string{"payments", "orders"}, Chunk: 7},
		Options{Exchanges: []string{"payments", "orders"}, Keys: []string{"payment.*", "order.#"}})
	want := []rabbitmqtest.Binding{{Exchange: "orders", Key: "order.#"}, {Exchange: "orders", Key: "payment.*"}, {Exchange: "payments", Key: "order.#"}, {Exchange: "payments", Key: "payment.*"}}
	if got := srv.Bindings(); !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings: %v, want %v", got, want)
	}
	body := `{"paymentId":"p-1","amount":25.5}`
	if n := srv.Publish(rabbitmqtest.Message{
		Exchange: "payments", Key: "payment.settled", Body: body, ContentType: "application/json",
		Headers: map[string]string{"Ce-Type": "PaymentSettled", "ce-specversion": "1.0"}, Count: -3,
	}); n != 1 {
		t.Fatalf("delivered to %d consumers, want 1", n)
	}
	if n := srv.Publish(rabbitmqtest.Message{Exchange: "payments", Key: "refund.made", Body: "{}"}); n != 0 {
		t.Fatalf("a key no binding matches was delivered to %d consumers", n)
	}
	srv.Publish(rabbitmqtest.Message{Exchange: "orders", Key: "order.placed.eu"})

	msgs := receive(t, a, 2)
	if string(msgs[0].Body) != body {
		t.Errorf("a body sent in several frames: %q", msgs[0].Body)
	}
	attrs := map[string]string{"ce-type": "PaymentSettled", "ce-specversion": "1.0", "count": "-3", "content-type": "application/json", broker.AttrSubject: "payment.settled"}
	if !reflect.DeepEqual(msgs[0].Attributes, attrs) {
		t.Errorf("attributes: %v, want %v", msgs[0].Attributes, attrs)
	}
	if msgs[0].Received.IsZero() {
		t.Error("no time of receipt")
	}
	if len(msgs[1].Body) != 0 || msgs[1].Attributes[broker.AttrSubject] != "order.placed.eu" {
		t.Errorf("a message with no body or properties: %+v", msgs[1])
	}
}

func TestEverythingByDefaultAndTheExchangeNamesAKeylessMessage(t *testing.T) {
	srv, a := listen(t, rabbitmqtest.Config{Exchanges: []string{"audit"}}, Options{Exchanges: []string{"audit"}})
	if got := srv.Bindings(); !reflect.DeepEqual(got, []rabbitmqtest.Binding{{Exchange: "audit", Key: "#"}}) {
		t.Fatalf("bindings: %v", got)
	}
	srv.Publish(rabbitmqtest.Message{Exchange: "audit", Key: "", Body: "hello"})
	if m := receive(t, a, 1)[0]; m.Attributes[broker.AttrSubject] != "audit" || string(m.Body) != "hello" {
		t.Errorf("a message published without a routing key: %+v", m)
	}
}

func TestCredentials(t *testing.T) {
	c := rabbitmqtest.Config{User: "evic", Password: "s3cret", VHost: "test", Exchanges: []string{"x"}}
	for name, o := range map[string]Options{
		"in the address": {URL: "amqp://evic:s3cret@HOST/test"},
		"in the environment": {URL: "amqp://HOST/test", Env: func(k string) string {
			return map[string]string{"RABBITMQ_USER": "evic", "RABBITMQ_PASSWORD": "s3cret"}[k]
		}},
		"the address wins": {URL: "amqp://evic:s3cret@HOST/test", Env: func(k string) string {
			return map[string]string{"RABBITMQ_USER": "other", "RABBITMQ_PASSWORD": "wrong"}[k]
		}},
	} {
		t.Run(name, func(t *testing.T) {
			o.Exchanges = []string{"x"}
			listen(t, c, o)
		})
	}
	// guest and guest are RabbitMQ's own default.
	listen(t, rabbitmqtest.Config{User: "guest", Password: "guest", Exchanges: []string{"x"}}, Options{Exchanges: []string{"x"}})
}

func TestTheBrokersRefusalIsReported(t *testing.T) {
	for name, tc := range map[string]struct {
		c    rabbitmqtest.Config
		o    Options
		want string
	}{
		"a wrong password":     {rabbitmqtest.Config{User: "evic", Password: "right", Exchanges: []string{"x"}}, Options{URL: "amqp://evic:wrong@HOST", Exchanges: []string{"x"}}, "ACCESS_REFUSED"},
		"no such virtual host": {rabbitmqtest.Config{VHost: "test", Exchanges: []string{"x"}}, Options{URL: "amqp://HOST/prod", Exchanges: []string{"x"}}, "vhost prod not found"},
		"no such exchange":     {rabbitmqtest.Config{Exchanges: []string{"x"}}, Options{Exchanges: []string{"x", "missing"}}, "no exchange 'missing'"},
	} {
		t.Run(name, func(t *testing.T) {
			_, a := closed(t, tc.c, tc.o)
			err := a.Open(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "wrong") {
				t.Fatalf("Open: %v, want it to say %q", err, tc.want)
			}
			if err := a.Close(context.Background()); err != nil {
				t.Errorf("Close after a failed Open: %v", err)
			}
		})
	}
}

func TestOpenFailsWhenNothingAnswers(t *testing.T) {
	srv, a := closed(t, rabbitmqtest.Config{}, Options{Exchanges: []string{"x"}})
	srv.Close()
	if err := a.Open(context.Background()); err == nil {
		t.Fatal("Open succeeded with no broker")
	}
}

func TestALostConnectionIsFatalAfterWhatArrived(t *testing.T) {
	srv, a := listen(t, rabbitmqtest.Config{Exchanges: []string{"x"}}, Options{Exchanges: []string{"x"}})
	srv.Publish(rabbitmqtest.Message{Exchange: "x", Key: "k", Body: "last"})
	if got := receive(t, a, 1); string(got[0].Body) != "last" {
		t.Fatalf("got %q", got[0].Body)
	}
	srv.Drop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.Receive(ctx); err == nil || !strings.Contains(err.Error(), "connection to the broker ended") {
		t.Fatalf("Receive after the broker went: %v", err)
	}
}

func TestADeletedQueueIsFatal(t *testing.T) {
	srv, a := listen(t, rabbitmqtest.Config{Exchanges: []string{"x"}}, Options{Exchanges: []string{"x"}})
	srv.Cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.Receive(ctx); err == nil || !strings.Contains(err.Error(), "queue is gone") {
		t.Fatalf("Receive after the consumer was cancelled: %v", err)
	}
}

func TestReceiveEndsWithItsContextAndCloseIsIdempotent(t *testing.T) {
	_, a := listen(t, rabbitmqtest.Config{Exchanges: []string{"x"}}, Options{Exchanges: []string{"x"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.Receive(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Receive on a cancelled context: %v", err)
	}
	for range 2 {
		if err := a.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
	unopened, err := New(Options{URL: "localhost", Exchanges: []string{"x"}, Env: noEnv})
	if err != nil {
		t.Fatal(err)
	}
	if err := unopened.Close(context.Background()); err != nil {
		t.Errorf("Close before Open: %v", err)
	}
}

func TestItSendsHeartbeats(t *testing.T) {
	srv, _ := listen(t, rabbitmqtest.Config{Exchanges: []string{"x"}, Heartbeat: 1}, Options{Exchanges: []string{"x"}})
	for deadline := time.Now().Add(5 * time.Second); srv.Heartbeats() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no heartbeat in five seconds at a one-second interval")
		}
	}
}

func TestNewReadsTheAddress(t *testing.T) {
	type address struct {
		host, port, vhost, user, pass string
		secure                        bool
	}
	for raw, want := range map[string]address{
		"localhost":                      {host: "localhost", port: "5672", vhost: "/", user: "guest", pass: "guest"},
		"amqp://mq.example:5673/test":    {host: "mq.example", port: "5673", vhost: "test", user: "guest", pass: "guest"},
		"amqps://u:p@mq.example/%2f":     {host: "mq.example", port: "5671", vhost: "/", user: "u", pass: "p", secure: true},
		"amqp://u:p%40ss@[::1]:5672/a/b": {host: "::1", port: "5672", vhost: "a/b", user: "u", pass: "p@ss"},
	} {
		a, err := New(Options{URL: raw, Exchanges: []string{"x"}, Env: noEnv})
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		if got := (address{a.host, a.port, a.vhost, a.user, a.pass, a.secure}); got != want {
			t.Errorf("%s: %+v, want %+v", raw, got, want)
		}
	}
}

func TestNewRefusesWhatItCannotUse(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.pem")
	empty := filepath.Join(t.TempDir(), "empty.pem")
	if err := os.WriteFile(empty, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("k", 256)
	for name, tc := range map[string]struct {
		o    Options
		want string
	}{
		"another scheme":      {Options{URL: "http://localhost", Exchanges: []string{"x"}}, "amqp:// or amqps://"},
		"no host":             {Options{URL: "amqp://", Exchanges: []string{"x"}}, "not a RabbitMQ address"},
		"a query":             {Options{URL: "amqp://localhost?heartbeat=5", Exchanges: []string{"x"}}, "not a RabbitMQ address"},
		"garbled":             {Options{URL: "amqp://u:s3cret@local host", Exchanges: []string{"x"}}, "not a RabbitMQ address"},
		"no exchange":         {Options{URL: "localhost"}, "no exchange"},
		"the default one":     {Options{URL: "localhost", Exchanges: []string{""}}, "default exchange"},
		"a long key":          {Options{URL: "localhost", Exchanges: []string{"x"}, Keys: []string{long}}, "255 bytes"},
		"a CA that is absent": {Options{URL: "localhost", Exchanges: []string{"x"}, Env: func(string) string { return missing }}, "RABBITMQ_CA"},
		"a CA with nothing":   {Options{URL: "localhost", Exchanges: []string{"x"}, Env: func(k string) string { return map[string]string{"RABBITMQ_CA": empty}[k] }}, "no PEM certificate"},
	} {
		if tc.o.Env == nil {
			tc.o.Env = noEnv
		}
		_, err := New(tc.o)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v, want it to say %q", name, err, tc.want)
		}
	}
}

func TestTableValuesReadAsText(t *testing.T) {
	// One field of every type RabbitMQ sends, then one it does not.
	raw := "\x01at\x01" + "\x01bb\xfe" + "\x01cB\xfe" + "\x01ds\xff\xfe" + "\x01eu\xff\xfe" +
		"\x01fI\xff\xff\xff\xfe" + "\x01gi\x00\x00\x00\x07" + "\x01hl\xff\xff\xff\xff\xff\xff\xff\xfe" +
		"\x01jf\x3f\xc0\x00\x00" + "\x01kd\x40\x09\x21\xfb\x54\x44\x2d\x18" +
		"\x01lS\x00\x00\x00\x02hi" + "\x01mx\x00\x00\x00\x01z" + "\x01nT\x00\x00\x00\x00\x00\x00\x00\x00" +
		"\x01oD\x02\x00\x00\x00\x07" + "\x01pF\x00\x00\x00\x03\x01qV" + "\x01rA\x00\x00\x00\x02t\x01" + "\x01sV"
	w := &writer{}
	w.longstr(raw)
	r := &reader{b: w.b}
	want := map[string]string{"a": "true", "b": "-2", "c": "254", "d": "-2", "e": "65534", "f": "-2", "g": "7", "h": "-2",
		"j": "1.5", "k": "3.141592653589793", "l": "hi", "m": "z", "n": "1970-01-01T00:00:00Z"}
	if got := r.table(); r.err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("table: %v (%v), want %v", got, r.err, want)
	}
	for name, raw := range map[string]string{"an unknown type": "\x01a?", "a short string": "\x01aS\x00\x00\x00\x09hi", "a cut name": "\x09a"} {
		w := &writer{}
		w.longstr(raw)
		r := &reader{b: w.b}
		if r.table(); r.err == nil {
			t.Errorf("%s was read without complaint", name)
		}
	}
}
