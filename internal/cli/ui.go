package cli

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/internal/store"
	"github.com/hungovercoders/evic/internal/ui"
)

func (a *App) uiCmd() *cobra.Command {
	var (
		addr, contractsDir string
		from               source
		reconnect          time.Duration
		buffer             int
	)
	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Listen as serve does, and watch the events arrive on a full-screen terminal UI",
		Long: `ui is serve with a screen. It listens exactly as serve does, with the same
flags bar --quiet, and answers the same HTTP API, so tests can run against it; and it
draws what it hears: a list of events as they arrive, with the one under
the cursor opened beside it: its envelope, what its contract says of it,
and its payload.

Keys: up and down (or k and j) move, / filters, i shows only events that
break their contract, f stops and starts following the newest event, tab
moves to the detail to scroll it, and q quits. A filter is text that an
event's type, source or id holds, or a where condition such as
data.paymentId:p-1.

It is the one interactive command: it needs a terminal, and has no --json.
In a script or a pipeline use serve, or tail for JSON lines.`,
		Example: `  evic ui
  evic ui --contracts ./asyncapi
  evic ui --bus payments
  evic ui --kafka localhost:9092 --topic payments`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := named(cmd, args); err != nil {
				return err
			}
			if buffer < 1 {
				return usagef(CodeFlag, "--buffer must be at least 1")
			}
			out, ok := a.Stdout.(*os.File)
			if a.json || !ok || !ui.IsTerminal(out) || !ui.IsTerminal(os.Stdin) {
				return usagef(CodeTerminal, "evic ui needs a terminal, and has no --json: use evic serve, or evic tail for JSON lines")
			}
			set, err := loadContracts(contractsDir)
			if err != nil {
				return err
			}
			return a.watch(out, listening{source: from, reconnect: reconnect, addr: addr, set: set, buffer: buffer})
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
	return cmd
}

// watch listens in the background and runs the UI in front of it. The
// UI ending ends the listening, and the listening failing ends the UI:
// either way the adapter cleans up before evic exits, and the terminal
// is itself again before anything is reported.
func (a *App) watch(out *os.File, l listening) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	msgs := make(chan ui.Msg, 1024)
	send := func(msg ui.Msg) {
		select {
		case msgs <- msg:
		case <-ctx.Done():
		}
	}
	ready := make(chan ui.Info, 1)
	l.ctx = ctx
	l.routes = func(api http.Handler) http.Handler { return api }
	l.started = func(url, adapter string) {
		source := "POST /v1/ingest"
		if adapter != "webhook" {
			source = l.source.what(url)
		}
		ready <- ui.Info{Version: Version, URL: url, Adapter: adapter, Source: source, Contracts: l.set.Types(), Limit: l.buffer,
			Colour: os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"}
	}
	l.heard = func(rec store.Record) { send(ui.Heard{Record: rec}) }
	l.skipped = func(err error) { send(ui.Skipped{Err: err}) }
	l.lost = func(string, error) { send(ui.Away{}) }
	l.back = func(_ string, _ time.Duration, resumed bool) { send(ui.Back{Missed: !resumed}) }
	listened := make(chan error, 1)
	go func() {
		listened <- a.listen(l)
		cancel()
	}()
	select {
	case err := <-listened:
		return err
	case info := <-ready:
		err := ui.Run(ctx, ui.New(info), os.Stdin, out, msgs)
		cancel()
		if failed := <-listened; failed != nil {
			return failed
		}
		if err != nil {
			return failf(CodeFailure, "ui: %w", err)
		}
		return nil
	}
}
