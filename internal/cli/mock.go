package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/internal/mock"
	"github.com/hungovercoders/evic/internal/safetext"
	"github.com/hungovercoders/evic/internal/store"
)

func (a *App) mockCmd() *cobra.Command {
	var (
		addr, contractsDir, to, source string
		every                          time.Duration
		buffer                         int
		quiet                          bool
	)
	cmd := &cobra.Command{
		Use:   "mock",
		Short: "Stand in for a service that is not there: publish events made from its AsyncAPI contracts",
		Long: `mock is serve with a publisher made from --contracts. For each message in
those AsyncAPI 3 documents it makes an event: the payload of one of the
message's examples when it gives any, and otherwise one built from its
schema. It publishes one every --every, going round the messages, and
delivers each to its own POST /v1/ingest, so /v1/events, absent and the
contracts' verdicts all work as they do for a real service.

POST /v1/mock publishes one event now: {"type": "PaymentSettled"}, with
"data" to lay over the payload, such as {"paymentId": "p-1"}, so a test
can say which event it wants and then ask for it. GET /v1/mock lists what
can be published. --every 0 publishes only when asked.

--to posts each event to a consumer as well, as a structured CloudEvent, so
a service that handles the events can be run before the one that publishes
them exists.

A payload built from a schema follows its types, required properties, enums,
defaults, formats, bounds and a pattern that can be written out. A message
that describes a whole CloudEvent is published as one. mock checks each against
its own contract when it starts and says which do not hold: give those
messages an example.

It runs until interrupted. --json makes the log lines JSON, as for serve.`,
		Example: `  evic mock --contracts ./asyncapi
  evic mock --contracts ./asyncapi --every 0                      # only when asked
  evic mock --contracts ./asyncapi --to http://localhost:8080/events
  curl http://127.0.0.1:4010/v1/mock                              # what it can publish
  curl -d '{"type":"PaymentSettled","data":{"paymentId":"p-1"}}' http://127.0.0.1:4010/v1/mock`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			switch {
			case buffer < 1:
				return usagef(CodeFlag, "--buffer must be at least 1")
			case every != 0 && every < 100*time.Millisecond:
				return usagef(CodeFlag, "--every must be at least 100ms, or 0 to publish only when asked")
			case contractsDir == "":
				return usagef(CodeContracts, "--contracts: evic mock makes its events from AsyncAPI documents, and was given none")
			}
			if to != "" {
				if u, err := url.Parse(to); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return usagef(CodeFlag, "--to must be an http or https address, such as http://localhost:8080/events")
				}
			}
			set, err := loadContracts(contractsDir)
			if err != nil {
				return err
			}
			m := &mock.Mock{Set: set, Source: source, To: to}
			return a.listen(listening{
				addr: addr, set: set, buffer: buffer,
				routes: func(api http.Handler) http.Handler {
					mux := http.NewServeMux()
					mux.Handle("/v1/mock", m.Handler())
					mux.Handle("/", api)
					return mux
				},
				started: func(url, adapter string) {
					m.Listening(url)
					a.announce(url, adapter, set.Types())
					a.mockSays(m, url, every)
				},
				heard: func(rec store.Record) {
					if !quiet {
						a.logEvent(rec)
					}
				},
				publish: func(ctx context.Context, url string) {
					if every > 0 {
						m.Run(ctx, every, a.mockTold)
					}
				},
			})
		},
	}
	cmd.Flags().StringVar(&contractsDir, "contracts", "", "directory of AsyncAPI 3 documents to make the events from, and to validate payloads against")
	cmd.Flags().DurationVar(&every, "every", 1500*time.Millisecond, "how long to wait between events; 0 publishes only when POST /v1/mock asks")
	cmd.Flags().StringVar(&to, "to", "", "also post each event, as a structured CloudEvent, to this address: the consumer under test")
	cmd.Flags().StringVar(&source, "source", mock.DefaultSource, "who the events say they are from")
	cmd.Flags().StringVar(&addr, "addr", DefaultAddr, "address to listen on (port 0 picks a free one)")
	cmd.Flags().IntVar(&buffer, "buffer", 1000, "how many events to keep; the oldest are dropped first")
	cmd.Flags().BoolVar(&quiet, "quiet", false, "do not log each event to stderr")
	return cmd
}

// mockSays tells whoever started the mock what it will publish, which of
// its payloads do not hold to their own contract, and how to ask for one.
func (a *App) mockSays(m *mock.Mock, url string, every time.Duration) {
	var broken []string
	for _, name := range m.Set.Types() {
		if _, valid, problems, err := m.Example(name, 0, nil); err == nil && valid != nil && !*valid {
			reason := ""
			if len(problems) > 0 {
				reason = fmt.Sprintf(" (%s: %s)", problems[0].Path, problems[0].Message)
			}
			broken = append(broken, name+reason)
		}
	}
	if a.json {
		if len(broken) > 0 {
			_ = json.NewEncoder(a.Stderr).Encode(map[string]any{"mock": "invalid", "types": broken})
		}
		return
	}
	pace := fmt.Sprintf("publishes an event every %s", every)
	if every == 0 {
		pace = "publishes when asked"
	}
	fmt.Fprintf(a.Stderr, "%s %s, made from the contracts. To ask for one:\n", a.paint(faint, "mock:"), pace)
	fmt.Fprintf(a.Stderr, "  curl -d '{\"type\":\"%s\"}' %s/v1/mock\n", safetext.Text(m.Set.Types()[0]), url)
	for _, name := range broken {
		fmt.Fprintf(a.Stderr, "%s the payload built for %s breaks its own contract: give the message an example\n", a.paint(red, "mock:"), safetext.Text(name))
	}
}

// mockTold reports an event the mock could not deliver. One that was
// delivered is logged when evic hears it, like any other.
func (a *App) mockTold(p mock.Published, err error) {
	var problem string
	switch {
	case err != nil:
		problem = err.Error()
	case p.To != nil && p.To.Error != "":
		problem = p.To.URL + ": " + p.To.Error
	case p.To != nil && p.To.Status >= 300:
		problem = fmt.Sprintf("%s answered %d to %s", p.To.URL, p.To.Status, p.Event.ID)
	default:
		return
	}
	if a.json {
		_ = json.NewEncoder(a.Stderr).Encode(map[string]any{"mock": "undelivered", "reason": problem})
		return
	}
	fmt.Fprintf(a.Stderr, "%s %s\n", a.paint(red, "mock:"), safetext.Text(strings.TrimSpace(problem)))
}
