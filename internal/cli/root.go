// Package cli wires the evic commands together.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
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

// usageError is a mistake on the command line: exit code 2.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return usageError{fmt.Sprintf(format, args...)}
}

// App holds the command tree and IO streams (swappable for tests).
type App struct {
	Root   *cobra.Command
	Stdout io.Writer
	Stderr io.Writer
	// Context, when set, replaces the one cancelled by Ctrl-C.
	Context context.Context
	// Listening, when set, is told the address a server bound.
	Listening func(addr string)

	json bool
}

// New builds the command tree.
func New() *App {
	a := &App{Stdout: os.Stdout, Stderr: os.Stderr}
	root := &cobra.Command{
		Use:   "evic",
		Short: "Catch events and serve what was heard over HTTP",
		Long: `evic is the event client that pairs with apic: apic calls, evic catches.
It listens for events, on an Amazon EventBridge bus (--bus) or delivered to
it over HTTP, keeps what it heard in memory and answers questions about
them over a small HTTP API, so a test can say "this command caused
that event" with the HTTP client it already has.

The API is GET /v1/events (or POST /v1/events/search), filtered by type and
by where=<path>:<value>; absent=3s asks that nothing matching turns up.
With --contracts each payload is checked against its AsyncAPI 3 message.

Exit codes: 0 ok · 1 evic could not do what was asked · 2 usage`,
		Example: `  evic serve                              # listen on 127.0.0.1:4010
  evic serve --contracts ./asyncapi       # and check payloads against their contracts
  evic serve --bus payments               # listen on an EventBridge bus
  evic tail payments                      # print the bus's events as JSON lines instead
  evic init --apic -C ./api               # write events.http into an apic project`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVar(&a.json, "json", false, "machine-readable JSON output")
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)
	root.AddCommand(a.serveCmd(), a.tailCmd(), a.initCmd(), a.versionCmd())
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err.Error()} })
	a.Root = root
	return a
}

// Main runs evic and returns its exit code.
func Main(args []string) int {
	return New().Run(args)
}

// Run executes one command line.
func (a *App) Run(args []string) int {
	a.Root.SetArgs(args)
	a.Root.SetOut(a.Stdout)
	a.Root.SetErr(a.Stderr)
	err := a.Root.Execute()
	if err == nil {
		return exitOK
	}
	code := exitFailure
	var usage usageError
	if errors.As(err, &usage) || isCobraUsage(err) {
		code = exitUsage
	}
	if a.json {
		_ = json.NewEncoder(a.Stderr).Encode(map[string]any{"error": err.Error(), "exit": code})
	} else {
		fmt.Fprintln(a.Stderr, "evic: "+err.Error())
	}
	return code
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

// context is cancelled by Ctrl-C or SIGTERM, which is how a listening
// command is asked to clean up and stop.
func (a *App) context() (context.Context, context.CancelFunc) {
	if a.Context != nil {
		return context.WithCancel(a.Context)
	}
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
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
