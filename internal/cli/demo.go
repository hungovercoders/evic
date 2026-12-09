package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/internal/demo"
	"github.com/hungovercoders/evic/internal/store"
	"github.com/hungovercoders/evic/internal/ui"
)

func (a *App) demoCmd() *cobra.Command {
	var (
		addr   string
		every  time.Duration
		screen bool
	)
	cmd := &cobra.Command{
		Use:   "demo",
		Short: "Try evic with no setup: a made-up payments service publishes events to it",
		Long: `demo is serve with something to hear. It starts evic as serve does, checks
payloads against a built-in AsyncAPI contract, and runs a made-up payments
service beside it that delivers an event to POST /v1/ingest every --every:
payments requested, settled and refunded, one settled with its amount as
text, which breaks its contract, and a receipt no contract covers. It
never publishes a PaymentFailed, so asking that none turns up is answered
yes.

Nothing is written, no bus is needed and nothing leaves the machine. The
HTTP API is the real one: ask it from another terminal with curl, apic or a
test. --ui shows the events on the full-screen UI of evic ui in place of the
log; it needs a terminal.

It runs until interrupted. --json makes the log lines JSON, as for serve.`,
		Example: `  evic demo                               # terminal 1
  curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'            # terminal 2
  curl 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=3s'   # nothing went wrong
  evic demo --ui                          # or watch them arrive on a screen`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if every < 100*time.Millisecond {
				return usagef(CodeFlag, "--every must be at least 100ms")
			}
			set, err := demo.Contracts()
			if err != nil {
				return failf(CodeFailure, "the demo's contract: %w", err)
			}
			l := listening{
				addr: addr, set: set, buffer: 1000,
				publish: func(ctx context.Context, url string) { demo.Publish(ctx, url, every) },
			}
			if screen {
				out, ok := a.Stdout.(*os.File)
				if a.json || !ok || !ui.IsTerminal(out) || !ui.IsTerminal(os.Stdin) {
					return usagef(CodeTerminal, "evic demo --ui needs a terminal, and has no --json: leave --ui out")
				}
				return a.watch(out, l)
			}
			l.routes = func(api http.Handler) http.Handler { return api }
			l.started = func(url, adapter string) {
				a.announce(url, adapter, set.Types())
				a.suggest(url, every)
			}
			l.heard = func(rec store.Record) { a.logEvent(rec) }
			return a.listen(l)
		},
	}
	cmd.Flags().StringVar(&addr, "addr", DefaultAddr, "address to listen on (port 0 picks a free one)")
	cmd.Flags().DurationVar(&every, "every", 1500*time.Millisecond, "how long the made-up service waits between events")
	cmd.Flags().BoolVar(&screen, "ui", false, "show the events on the full-screen terminal UI in place of the log (needs a terminal)")
	return cmd
}

// suggest says what is going on and what to ask, for someone who has
// just met evic. With --json the log is for a program, and says nothing
// a program did not ask for.
func (a *App) suggest(url string, every time.Duration) {
	if a.json {
		return
	}
	fmt.Fprintf(a.Stderr, "%s a made-up payments service publishes an event every %s. In another terminal:\n", a.paint(faint, "demo:"), every)
	for _, ask := range []string{"/v1/events?type=PaymentSettled", "/v1/events?where=data.paymentId:p-1000", "/v1/events?type=PaymentFailed&absent=3s"} {
		fmt.Fprintf(a.Stderr, "  curl '%s%s'\n", url, ask)
	}
}
