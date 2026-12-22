// Package cli wires the evic commands together.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/hungovercoders/evic/internal/safetext"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/spf13/cobra"
)

// Version is set at build time via -ldflags.
var Version = "dev"

// Exit codes. They are a public contract: see docs/architecture.md.
const (
	exitOK      = 0
	exitFailure = 1 // evic could not do what was asked
	exitUsage   = 2 // the command line was wrong
)

// App holds the command tree and IO streams (swappable for tests).
type App struct {
	Root   *cobra.Command
	Stdout io.Writer
	Stderr io.Writer
	// Stdin, when set, replaces the process's for evic mcp.
	Stdin io.Reader
	// Context, when set, replaces the one cancelled by Ctrl-C.
	Context context.Context
	// Listening, when set, is told the address a server bound.
	Listening func(addr string)
	// Colour, when set, colours the lines serve logs even when stderr
	// is not a terminal.
	Colour bool

	json bool
}

// New builds the command tree.
func New() *App {
	a := &App{Stdout: os.Stdout, Stderr: os.Stderr}
	root := &cobra.Command{
		Use:   "evic",
		Short: "Catch events and serve what was heard over HTTP",
		Long: `evic catches events and answers questions about them over HTTP.
It listens for events, on an Amazon EventBridge bus (--bus), an Amazon
SNS topic (--sns), Kafka topics (--kafka), NATS subjects (--nats), RabbitMQ exchanges (--rabbitmq),
a Cloudflare Queue (--cloudflare-queue) or delivered to it over HTTP,
keeps what it heard in memory and answers questions about them over a
small HTTP API, so a test can say "this command caused that event" with any HTTP client: curl, a
test runner, an agent, or apic (evic init --apic).

The API is GET /v1/events (or POST /v1/events/search), filtered by type and
by where=<path>:<value>; absent=3s asks that nothing matching turns up.
With --contracts each payload is checked against its AsyncAPI 3 message.

Exit codes: 0 ok · 1 evic could not do what was asked · 2 usage. An error
carries a stable code (E101, E202, ...); --json prints it as one object.`,
		Example: `  evic serve                              # listen on 127.0.0.1:4010
  evic serve --contracts ./asyncapi       # and check payloads against their contracts
  evic serve --bus payments               # listen on an EventBridge bus
  evic ui --contracts ./asyncapi          # the same, on a screen that lists events as they arrive
  evic demo                               # try it with no setup: a made-up service publishes to it
  evic mock --contracts ./asyncapi        # stand in for a service: events made from its contracts
  evic check --contracts ./asyncapi -C .  # before any of it runs: the contracts, and what the tests ask
  evic tail payments                      # print the bus's events as JSON lines instead
  evic init --apic -C ./api               # write events.http into an apic project
  evic mcp                                # the events as tools for an AI agent
  evic skill install                      # brief an AI agent on evic`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVar(&a.json, "json", false, "machine-readable JSON output")
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)
	root.AddCommand(a.serveCmd(), a.tailCmd(), a.uiCmd(), a.demoCmd(), a.mockCmd(), a.checkCmd(), a.initCmd(), a.mcpCmd(), a.skillCmd(), a.versionCmd())
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usagef(CodeFlag, "%v", err) })
	a.Root = root
	return a
}

// Main runs evic and returns its exit code.
func Main(args []string) int {
	return New().Run(args)
}

// Run executes one command line.
func (a *App) Run(args []string) int {
	if len(args) > 0 && args[0] == "--version" {
		// What most people type first; the command is `evic version`.
		args = append([]string{"version"}, args[1:]...)
	}
	// A flag cobra refuses is reported before --json is read from it.
	a.json = slices.Contains(args, "--json")
	a.Root.SetArgs(args)
	a.Root.SetOut(a.Stdout)
	a.Root.SetErr(a.Stderr)
	err := a.Root.Execute()
	if err == nil {
		return exitOK
	}
	entry := entryFor(err)
	if a.json {
		_ = json.NewEncoder(a.Stderr).Encode(map[string]any{
			"error": err.Error(), "exit": entry.Exit,
			"code": entry.Code, "hint": entry.Hint, "docs": entry.Code.URL(),
		})
	} else {
		fmt.Fprintln(a.Stderr, "evic: "+safetext.Lines(err.Error()))
		fmt.Fprintf(a.Stderr, "  %s (%s: %s)\n", entry.Hint, entry.Code, entry.Code.URL())
	}
	return entry.Exit
}

// isCobraUsage recognises cobra's own complaints (an unknown command, the
// wrong number of arguments), which carry no type of their own.
func isCobraUsage(err error) bool {
	for _, lead := range []string{"unknown command", "accepts ", "requires ", "unknown flag", "unknown shorthand", "invalid argument"} {
		if len(err.Error()) >= len(lead) && err.Error()[:len(lead)] == lead {
			return true
		}
	}
	return false
}

// context is cancelled by Ctrl-C, SIGTERM or the terminal closing
// (SIGHUP), which is how a listening command is asked to clean up and
// stop.
func (a *App) context() (context.Context, context.CancelFunc) {
	if a.Context != nil {
		return context.WithCancel(a.Context)
	}
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}

func (a *App) writeJSON(v any) error {
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func (a *App) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Long:  "Print the version. evic --version does the same.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if a.json {
				return a.writeJSON(map[string]string{"version": Version})
			}
			fmt.Fprintln(a.Stdout, "evic "+Version)
			return nil
		},
	}
}
