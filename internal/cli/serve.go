package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/internal/safetext"
	"github.com/hungovercoders/evic/internal/server"
	"github.com/hungovercoders/evic/internal/store"
)

// DefaultAddr is where serve and tail listen unless told otherwise.
const DefaultAddr = "127.0.0.1:4010"

func (a *App) serveCmd() *cobra.Command {
	var (
		addr, contractsDir string
		from               source
		reconnect          time.Duration
		buffer             int
		quiet              bool
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Listen for events and answer questions about them over HTTP",
		Long: `serve keeps the events it hears in memory and serves them at /v1/events.
Without --bus, --sns, --nats, --kafka, --rabbitmq or --cloudflare-queue,
events are delivered to POST /v1/ingest, one JSON event or an array of them.

With --bus it listens on that Amazon EventBridge bus instead: it puts a
temporary rule and SQS queue on the bus, both named evic-<random>, and
removes them when it stops. --pattern narrows the rule to an EventBridge
event pattern; the default is every event on the bus. AWS is found as the
AWS CLI finds it: AWS_REGION, AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY or
the shared credentials file, and AWS_ENDPOINT_URL for an emulator.

With --sns it listens on that Amazon SNS topic, named by its ARN: it
subscribes a temporary SQS queue named evic-<random> to the topic, with raw
delivery, and removes both when it stops. AWS is found as for --bus.

With --nats it subscribes on that NATS server, to every subject or to each
--subject given, and leaves nothing behind. Credentials go in the address
(nats://user:password@host or nats://token@host) or in NATS_USER and
NATS_PASSWORD, or NATS_TOKEN.

With --kafka it reads each --topic of that Kafka cluster from where the
topic ends when evic starts, without joining a consumer group, and leaves
nothing behind. KAFKA_USERNAME and KAFKA_PASSWORD log in with SASL (PLAIN, or
KAFKA_SASL_MECHANISM=SCRAM-SHA-256 or SCRAM-SHA-512); tls://host:port asks
for TLS.

With --rabbitmq it declares a queue of its own on that RabbitMQ broker, binds
it to each --exchange with each --routing-key (every message on a topic
exchange when none is given) and reads from it. The queue is exclusive and
goes with the connection, so nothing is left behind and no other consumer
loses a message. Credentials go in the address (amqp://user:password@host)
or in RABBITMQ_USER and RABBITMQ_PASSWORD; the default is guest and guest.

With --cloudflare-queue it pulls that Cloudflare Queue, named by its name or
ID, once a second while it is empty, and creates nothing. Pulling is
consuming: what evic hears it takes off the queue, so give it a queue of its
own. The queue must be set up for HTTP pull (wrangler queues consumer http
add); evic refuses one a Worker consumes. The account and an API token that
may read and write Queues come from CLOUDFLARE_ACCOUNT_ID and
CLOUDFLARE_API_TOKEN.

CloudEvents (structured or binary mode) and EventBridge events are both read,
and either way the payload is under data. An SNS, NATS, Kafka, RabbitMQ or
Cloudflare Queues message that is neither is read whole as the payload, with
its topic, subject, routing key or queue as its type.

It runs until interrupted. Each event is logged to stderr as it arrives;
--json makes those lines JSON, and --quiet drops them.`,
		Example: `  evic serve
  evic serve --addr 127.0.0.1:0 --contracts ./asyncapi
  evic serve --bus payments --pattern settled.json
  evic serve --sns arn:aws:sns:eu-west-2:123456789012:orders
  evic serve --nats nats://localhost:4222 --subject 'payments.>'
  evic serve --kafka localhost:9092 --topic payments
  evic serve --rabbitmq amqp://localhost --exchange payments --routing-key 'payment.#'
  evic serve --cloudflare-queue payments-evic
  curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1'`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := named(cmd, args); err != nil {
				return err
			}
			if buffer < 1 {
				return usagef(CodeFlag, "--buffer must be at least 1")
			}
			set, err := loadContracts(contractsDir)
			if err != nil {
				return err
			}
			return a.listen(listening{
				source: from, reconnect: reconnect,
				addr: addr, set: set, buffer: buffer,
				routes:  func(api http.Handler) http.Handler { return api },
				started: func(url, adapter string) { a.announce(url, adapter, set.Types()) },
				heard: func(rec store.Record) {
					if !quiet {
						a.logEvent(rec)
					}
				},
			})
		},
	}
	cmd.Flags().StringVar(&from.bus, "bus", "", "listen on this EventBridge bus (a name or an ARN) instead of POST /v1/ingest")
	cmd.Flags().StringVar(&from.pattern, "pattern", "", "file holding an EventBridge event pattern; with --bus, only matching events are caught")
	cmd.Flags().StringVar(&from.sns, "sns", "", "listen on this Amazon SNS topic (its ARN) instead of POST /v1/ingest")
	cmd.Flags().StringVar(&from.nats, "nats", "", "listen on this NATS server (nats://host:port or tls://host:port) instead of POST /v1/ingest")
	cmd.Flags().StringArrayVar(&from.subjects, "subject", nil, "NATS subject to listen on, wildcards allowed; repeat for more (with --nats; default every subject)")
	cmd.Flags().StringVar(&from.kafka, "kafka", "", "read from this Kafka cluster (host:port or tls://host:port, comma-separated) instead of POST /v1/ingest")
	cmd.Flags().StringArrayVar(&from.topics, "topic", nil, "Kafka topic to read, from where it ends now; repeat for more (with --kafka)")
	cmd.Flags().StringVar(&from.rabbit, "rabbitmq", "", "listen on this RabbitMQ broker (amqp://host:port/vhost or amqps://host:port/vhost) instead of POST /v1/ingest")
	cmd.Flags().StringArrayVar(&from.exchange, "exchange", nil, "RabbitMQ exchange to bind a queue of evic's own to; repeat for more (with --rabbitmq)")
	cmd.Flags().StringArrayVar(&from.keys, "routing-key", nil, "binding key for each exchange, * and # allowed; repeat for more (with --rabbitmq; default #, every message on a topic exchange)")
	cmd.Flags().StringVar(&from.cfqueue, "cloudflare-queue", "", "listen on this Cloudflare Queue, by name or ID, instead of for deliveries; it must be set up for HTTP pull, and evic takes what it hears off the queue (needs CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN)")
	cmd.Flags().DurationVar(&reconnect, "reconnect", 0, "keep trying this long to listen again when the connection to NATS, Kafka or RabbitMQ ends, such as 30s; the default is to stop with E203")
	cmd.Flags().StringVar(&addr, "addr", DefaultAddr, "address to listen on (port 0 picks a free one)")
	cmd.Flags().StringVar(&contractsDir, "contracts", "", "directory of AsyncAPI 3 documents to validate payloads against")
	cmd.Flags().IntVar(&buffer, "buffer", 1000, "how many events to keep; the oldest are dropped first")
	cmd.Flags().BoolVar(&quiet, "quiet", false, "do not log each event to stderr")
	return cmd
}

// announce says where evic is listening, on stderr so stdout stays clean.
func (a *App) announce(url, adapter string, types []string) {
	if a.json {
		_ = json.NewEncoder(a.Stderr).Encode(map[string]any{"listening": url, "adapter": adapter, "contracts": types})
		return
	}
	fmt.Fprintf(a.Stderr, "evic %s listening on %s (%s adapter)\n", Version, a.paint(bold, url), adapter)
	if len(types) > 0 {
		fmt.Fprintf(a.Stderr, "%s %s\n", a.paint(faint, "validating:"), safetext.Text(strings.Join(types, ", ")))
	}
}

func (a *App) logEvent(rec store.Record) {
	if a.json {
		_ = json.NewEncoder(a.Stderr).Encode(server.EventOf(rec))
		return
	}
	verdict := ""
	if rec.Valid != nil {
		verdict = a.paint(faint, " · ") + a.paint(green, "valid")
		if !*rec.Valid {
			reasons := ""
			for _, p := range rec.Errors {
				reasons += fmt.Sprintf(" (%s: %s)", safetext.Text(p.Path), safetext.Text(p.Message))
			}
			verdict = a.paint(faint, " · ") + a.paint(red, "INVALID") + reasons
		}
	}
	fmt.Fprintf(a.Stderr, "%s  %s  %s%s\n", a.paint(faint, safetext.Text(rec.Time)), a.paint(cyan, safetext.Text(rec.Type)), safetext.Text(rec.ID), verdict)
}
