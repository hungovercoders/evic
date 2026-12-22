package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hungovercoders/evic/internal/broker/cloudflare/cloudflaretest"
)

// onCloudflare starts a stand-in for Cloudflare's API and points evic
// at it.
func onCloudflare(t *testing.T, queues ...cloudflaretest.Queue) *cloudflaretest.Server {
	t.Helper()
	api := cloudflaretest.Start(queues...)
	t.Cleanup(api.Close)
	t.Setenv("CLOUDFLARE_API_BASE_URL", api.URL)
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", cloudflaretest.Account)
	t.Setenv("CLOUDFLARE_API_TOKEN", cloudflaretest.Token)
	return api
}

func TestServeCloudflareQueueCatchesWhatItPulls(t *testing.T) {
	api := onCloudflare(t, cloudflaretest.Queue{Name: "payments-evic", Consumer: "http_pull"})
	url, _, stderr, wait := start(t, "serve", "--cloudflare-queue", "payments-evic", "--contracts", filepath.Join("..", "contracts", "testdata"))
	if code, body := send(t, "GET", url+"/v1/health", ""); code != 200 || !strings.Contains(body, `"adapter":"cloudflare"`) {
		t.Fatalf("health: %d %s", code, body)
	}
	// There is a queue, so there is nothing to deliver to.
	if code, body := send(t, "POST", url+"/v1/ingest", settled); code != 404 || !strings.Contains(body, `"not-found"`) {
		t.Errorf("ingest with --cloudflare-queue: %d %s", code, body)
	}

	// A CloudEvent keeps its own name, and is checked against its contract.
	api.Send("payments-evic", "json", settled)
	// A message with no envelope is named after the queue, whether it
	// was sent as JSON or as text.
	api.Send("payments-evic", "json", `{"refundId":"r-1"}`)
	api.Send("payments-evic", "text", `{"refundId":"r-2"}`)

	var body string
	eventually(t, "the three events are queryable", func() bool {
		_, body = send(t, "GET", url+"/v1/events", "")
		return strings.Contains(body, `"count":3`)
	})
	for _, want := range []string{
		`"id":"e-1","type":"PaymentSettled","source":"payments-api"`, `"valid":true`,
		`"type":"payments-evic","source":""`, `"data":{"refundId":"r-1"},"valid":null`, `"data":{"refundId":"r-2"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the events lack %s: %s", want, body)
		}
	}
	if _, acked := api.Counts(); acked != 3 {
		t.Errorf("acknowledged %d of 3", acked)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d, want 0: %s", code, stderr.String())
	}
	log := stderr.String()
	if !strings.Contains(log, "(cloudflare adapter)") || !strings.Contains(log, "warning: evic takes each message off the queue payments-evic") || strings.Contains(log, cloudflaretest.Token) {
		t.Errorf("the log: %s", log)
	}
}

func TestTailCloudflareQueuePrintsJSONLines(t *testing.T) {
	api := onCloudflare(t, cloudflaretest.Queue{Name: "payments-evic", Consumer: "http_pull"})
	_, stdout, stderr, wait := start(t, "tail", "--cloudflare-queue", cloudflaretest.ID(0))
	api.Send("payments-evic", "json", settled)
	eventually(t, "the event is printed", func() bool { return strings.HasSuffix(stdout.String(), "\n") })
	if got := stdout.String(); !strings.HasPrefix(got, `{"id":"e-1","type":"PaymentSettled","source":"payments-api"`) {
		t.Errorf("tail printed %s", got)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d", code)
	}
	if !strings.Contains(stderr.String(), "tailing the Cloudflare queue "+cloudflaretest.ID(0)+" (cloudflare adapter)") {
		t.Errorf("the log: %s", stderr.String())
	}
}

func TestCloudflareQueueUsage(t *testing.T) {
	onCloudflare(t)
	pattern := filepath.Join(t.TempDir(), "pattern.json")
	_ = os.WriteFile(pattern, []byte(`{}`), 0o600)
	for name, args := range map[string][]string{
		"an empty name":                {"serve", "--cloudflare-queue", ""},
		"a name that is a path":        {"serve", "--cloudflare-queue", "a/b"},
		"a bus as well":                {"serve", "--cloudflare-queue", "q", "--bus", "payments"},
		"tail's bus as well":           {"tail", "payments", "--cloudflare-queue", "q"},
		"a topic as well":              {"serve", "--cloudflare-queue", "q", "--sns", "arn:aws:sns:eu-west-2:123456789012:orders"},
		"NATS as well":                 {"serve", "--cloudflare-queue", "q", "--nats", "localhost"},
		"Kafka as well":                {"serve", "--cloudflare-queue", "q", "--kafka", "localhost", "--topic", "a"},
		"RabbitMQ as well":             {"serve", "--cloudflare-queue", "q", "--rabbitmq", "amqp://localhost", "--exchange", "a"},
		"a subject, which is NATS's":   {"serve", "--cloudflare-queue", "q", "--subject", "a"},
		"a pattern, which is a bus's":  {"serve", "--cloudflare-queue", "q", "--pattern", pattern},
		"reconnecting, which it never": {"serve", "--cloudflare-queue", "q", "--reconnect", "30s"},
	} {
		if code, _, stderr := run(t, args...); code != exitUsage || !strings.HasPrefix(stderr, "evic: ") {
			t.Errorf("%s: exit %d %q, want 2 and a message", name, code, stderr)
		}
	}
	for _, unset := range []string{"CLOUDFLARE_ACCOUNT_ID", "CLOUDFLARE_API_TOKEN"} {
		t.Run(unset, func(t *testing.T) {
			t.Setenv(unset, "")
			code, _, stderr := run(t, "serve", "--cloudflare-queue", "q", "--json")
			if code != exitUsage || !strings.Contains(stderr, `"code":"E113"`) || !strings.Contains(stderr, "set "+unset) {
				t.Errorf("without %s: exit %d %s", unset, code, stderr)
			}
		})
	}
}

// A queue evic should not pull, or a token Cloudflare refuses, is a
// failure, not a mistake on the command line: E202, exit 1, and the
// queue is left as it was.
func TestCloudflareQueueRefusalIsE202(t *testing.T) {
	api := onCloudflare(t, cloudflaretest.Queue{Name: "worked", Consumer: "worker"}, cloudflaretest.Queue{Name: "idle"})
	for queue, want := range map[string]string{
		"worked": "consumed by the Worker worked-consumer",
		"idle":   "wrangler queues consumer http add idle",
		"nope":   "no queue named nope",
	} {
		code, _, stderr := run(t, "serve", "--cloudflare-queue", queue, "--addr", "127.0.0.1:0", "--json")
		if code != exitFailure || !strings.Contains(stderr, `"code":"E202"`) || !strings.Contains(stderr, want) {
			t.Errorf("%s: exit %d %s", queue, code, stderr)
		}
	}
	t.Setenv("CLOUDFLARE_API_TOKEN", "wrong-s3cret")
	code, _, stderr := run(t, "serve", "--cloudflare-queue", "idle", "--addr", "127.0.0.1:0", "--json")
	if code != exitFailure || !strings.Contains(stderr, "refused the token") || strings.Contains(stderr, "s3cret") {
		t.Errorf("a refused token: exit %d %s", code, stderr)
	}
	if pulls, _ := api.Counts(); pulls != 0 {
		t.Error("a queue was pulled")
	}
}
