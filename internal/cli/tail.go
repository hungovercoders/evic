package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/internal/server"
	"github.com/hungovercoders/evic/internal/store"
)

func (a *App) tailCmd() *cobra.Command {
	var (
		addr, contractsDir string
		from               source
		reconnect          time.Duration
	)
	cmd := &cobra.Command{
		Use:   "tail [bus]",
		Short: "Print events as JSON lines as they arrive",
		Long: `tail writes each event to stdout as one line of JSON, in the shape
/v1/events returns them. Given a bus it listens on that Amazon EventBridge
bus, as serve --bus does; given --sns it subscribes a queue to that SNS
topic, as serve --sns does; given --nats it subscribes on that NATS server, as
serve --nats does; given --kafka it reads that cluster's topics, as serve
--kafka does; given --rabbitmq it binds a queue to that broker's exchanges,
as serve --rabbitmq does; given --cloudflare-queue it pulls that Cloudflare
Queue, as serve --cloudflare-queue does, taking what it hears off the queue;
given none of them it listens for deliveries to POST /v1/ingest. Nothing is kept and there is no /v1/events to ask. It runs
until interrupted, and its output is the same with or without --json.`,
		Example: `  evic tail
  evic tail payments
  evic tail --sns arn:aws:sns:eu-west-2:123456789012:orders
  evic tail --nats nats://localhost:4222 --subject 'payments.>'
  evic tail --kafka localhost:9092 --topic payments
  evic tail --rabbitmq amqp://localhost --exchange payments
  evic tail --cloudflare-queue payments-evic
  evic tail payments --contracts ./asyncapi | jq 'select(.valid == false)'`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := named(cmd, args); err != nil {
				return err
			}
			if len(args) == 1 {
				from.bus = args[0]
			}
			set, err := loadContracts(contractsDir)
			if err != nil {
				return err
			}
			out := json.NewEncoder(a.Stdout)
			out.SetEscapeHTML(false)
			return a.listen(listening{
				source: from, reconnect: reconnect,
				addr: addr, set: set, buffer: 1,
				routes: func(api http.Handler) http.Handler {
					mux := http.NewServeMux()
					mux.Handle("/v1/ingest", api)
					mux.Handle("/v1/health", api)
					mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
						server.Fail(w, http.StatusNotFound, "not-found", "", "no such route: evic tail keeps nothing to ask about, so it has only /v1/ingest and /v1/health")
					})
					return mux
				},
				started: func(url, adapter string) {
					fmt.Fprintf(a.Stderr, "evic %s tailing %s (%s adapter)\n", Version, from.what(url), adapter)
				},
				heard: func(rec store.Record) { _ = out.Encode(server.EventOf(rec)) },
			})
		},
	}
	cmd.Flags().StringVar(&from.pattern, "pattern", "", "file holding an EventBridge event pattern; with a bus, only matching events are printed")
	cmd.Flags().StringVar(&from.sns, "sns", "", "listen on this Amazon SNS topic (its ARN) instead of a bus or POST /v1/ingest")
	cmd.Flags().StringVar(&from.nats, "nats", "", "listen on this NATS server (nats://host:port or tls://host:port) instead of a bus or POST /v1/ingest")
	cmd.Flags().StringArrayVar(&from.subjects, "subject", nil, "NATS subject to listen on, wildcards allowed; repeat for more (with --nats; default every subject)")
	cmd.Flags().StringVar(&from.kafka, "kafka", "", "read from this Kafka cluster (host:port or tls://host:port, comma-separated) instead of a bus or POST /v1/ingest")
	cmd.Flags().StringArrayVar(&from.topics, "topic", nil, "Kafka topic to read, from where it ends now; repeat for more (with --kafka)")
	cmd.Flags().StringVar(&from.rabbit, "rabbitmq", "", "listen on this RabbitMQ broker (amqp://host:port/vhost or amqps://host:port/vhost) instead of a bus or POST /v1/ingest")
	cmd.Flags().StringArrayVar(&from.exchange, "exchange", nil, "RabbitMQ exchange to bind a queue of evic's own to; repeat for more (with --rabbitmq)")
	cmd.Flags().StringArrayVar(&from.keys, "routing-key", nil, "binding key for each exchange, * and # allowed; repeat for more (with --rabbitmq; default #, every message on a topic exchange)")
	cmd.Flags().StringVar(&from.cfqueue, "cloudflare-queue", "", "listen on this Cloudflare Queue, by name or ID, instead of for deliveries; it must be set up for HTTP pull, and evic takes what it hears off the queue (needs CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN)")
	cmd.Flags().DurationVar(&reconnect, "reconnect", 0, "keep trying this long to listen again when the connection to NATS, Kafka or RabbitMQ ends, such as 30s; the default is to stop with E203")
	cmd.Flags().StringVar(&addr, "addr", DefaultAddr, "address to listen on (port 0 picks a free one)")
	cmd.Flags().StringVar(&contractsDir, "contracts", "", "directory of AsyncAPI 3 documents to validate payloads against")
	return cmd
}
