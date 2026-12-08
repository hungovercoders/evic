package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/internal/server"
	"github.com/hungovercoders/evic/internal/store"
)

// DefaultAddr is where serve and tail listen unless told otherwise.
const DefaultAddr = "127.0.0.1:4010"

func (a *App) serveCmd() *cobra.Command {
	var (
		addr, contractsDir string
		from               source
		buffer             int
		quiet              bool
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Listen for events and answer questions about them over HTTP",
		Long: `serve keeps the events it hears in memory and serves them at /v1/events.
Without --bus, events are delivered to POST /v1/ingest, one JSON event or an
array of them. With --bus it listens on that Amazon EventBridge bus instead:
it puts a temporary rule and SQS queue on the bus, both named evic-<random>,
and removes them when it stops. --pattern narrows the rule to an EventBridge
event pattern; the default is every event on the bus.

CloudEvents (structured or binary mode) and EventBridge events are both read,
and either way the payload is under data. AWS is found as the AWS CLI finds
it: AWS_REGION, AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY or the shared
credentials file, and AWS_ENDPOINT_URL for an emulator.

It runs until interrupted. Each event is logged to stderr as it arrives;
--json makes those lines JSON, and --quiet drops them.`,
		Example: `  evic serve
  evic serve --addr 127.0.0.1:0 --contracts ./asyncapi
  evic serve --bus payments --pattern settled.json
  curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1'`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if buffer < 1 {
				return usagef(CodeFlag, "--buffer must be at least 1")
			}
			set, err := loadContracts(contractsDir)
			if err != nil {
				return err
			}
			return a.listen(listening{
				source: from,
				addr:   addr, set: set, buffer: buffer,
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
	fmt.Fprintf(a.Stderr, "evic %s listening on %s (%s adapter)\n", Version, url, adapter)
	if len(types) > 0 {
		fmt.Fprintf(a.Stderr, "validating: %s\n", strings.Join(types, ", "))
	}
}

func (a *App) logEvent(rec store.Record) {
	if a.json {
		_ = json.NewEncoder(a.Stderr).Encode(server.EventOf(rec))
		return
	}
	verdict := ""
	if rec.Valid != nil {
		verdict = " · valid"
		if !*rec.Valid {
			verdict = " · INVALID"
			for _, p := range rec.Errors {
				verdict += fmt.Sprintf(" (%s: %s)", p.Path, p.Message)
			}
		}
	}
	fmt.Fprintf(a.Stderr, "%s  %s  %s%s\n", rec.Time, rec.Type, rec.ID, verdict)
}
