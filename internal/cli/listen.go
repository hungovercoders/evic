// What serve and tail share: an adapter, opened and closed around a loop
// that reads each message as an event, validates it and keeps it.

package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/eventbridge"
	"github.com/hungovercoders/evic/internal/broker/webhook"
	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/envelope"
	"github.com/hungovercoders/evic/internal/server"
	"github.com/hungovercoders/evic/internal/store"
)

// closeTimeout is how long an adapter gets to remove what it created
// once the run is over.
const closeTimeout = 30 * time.Second

// loadContracts reads --contracts; no directory means no validation.
func loadContracts(dir string) (*contracts.Set, error) {
	if dir == "" {
		return nil, nil
	}
	set, err := contracts.Load(dir)
	if err != nil {
		return nil, usagef(CodeContracts, "--contracts: %v", err)
	}
	return set, nil
}

// pump moves events from the adapter into the store until ctx ends,
// telling heard about each one. A message evic cannot read is reported
// and skipped: one bad event must not end a test run.
func (a *App) pump(ctx context.Context, adapter broker.Adapter, set *contracts.Set, st *store.Store, heard func(store.Record)) error {
	for {
		msgs, err := adapter.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return failf(CodeListen, "%s: %w", adapter.Name(), err)
		}
		for _, m := range msgs {
			ev, err := envelope.Read(m)
			if err != nil {
				fmt.Fprintf(a.Stderr, "skipped a message: %v\n", err)
				continue
			}
			valid, problems := set.Validate(ev.Type, ev.Data)
			heard(st.Add(ev, valid, problems))
		}
	}
}

// closeAdapter removes what the adapter created, on a context of its own:
// the run's is already cancelled.
func (a *App) closeAdapter(adapter broker.Adapter) {
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	if err := adapter.Close(ctx); err != nil {
		fmt.Fprintf(a.Stderr, "evic: cleaning up %s: %v\n", adapter.Name(), err)
	}
}

// source says where events come from: a bus, or deliveries over HTTP when
// no bus is named.
type source struct {
	bus     string
	pattern string // a file holding an EventBridge event pattern
}

// adapter builds the source's adapter, and the handler for POST
// /v1/ingest when it has one.
func (s source) adapter() (broker.Adapter, http.Handler, error) {
	if s.bus == "" {
		if s.pattern != "" {
			return nil, nil, usagef(CodePattern, "--pattern filters a bus: give --bus as well")
		}
		hook := webhook.New()
		return hook, hook.Handler(), nil
	}
	var pattern []byte
	if s.pattern != "" {
		raw, err := os.ReadFile(s.pattern)
		if err != nil {
			return nil, nil, usagef(CodePattern, "--pattern: %v", err)
		}
		if _, err := eventbridge.CheckPattern(raw); err != nil {
			return nil, nil, usagef(CodePattern, "--pattern: %s: %v", s.pattern, err)
		}
		pattern = raw
	}
	bus, err := eventbridge.New(eventbridge.Options{Bus: s.bus, Pattern: pattern})
	if err != nil {
		return nil, nil, failf(CodeAWS, "eventbridge: %w", err)
	}
	return bus, nil, nil
}

// listening is one run of serve or tail.
type listening struct {
	source source
	addr   string
	set    *contracts.Set
	buffer int
	// routes picks what the HTTP server answers, given the full API.
	routes func(api http.Handler) http.Handler
	// started is told the base URL and the adapter once events will be caught.
	started func(url, adapter string)
	heard   func(store.Record)
}

// listen opens the adapter, serves HTTP and pumps events until the
// context ends (Ctrl-C) or something fails, then cleans up.
func (a *App) listen(l listening) error {
	adapter, ingest, err := l.source.adapter()
	if err != nil {
		return err
	}
	ctx, stop := a.context()
	defer stop()

	st := store.New(l.buffer)
	srv := &server.Server{Store: st, Version: Version, Adapter: adapter.Name(), Ingest: ingest}
	ln, err := net.Listen("tcp", l.addr)
	if err != nil {
		return usagef(CodeAddr, "--addr: %v", err)
	}
	httpServer := &http.Server{Handler: l.routes(srv.Handler()), ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(ln) }()

	if err := adapter.Open(ctx); err != nil {
		_ = httpServer.Close()
		if ctx.Err() != nil {
			return nil // interrupted while opening; Open has cleaned up
		}
		return failf(CodeOpen, "%s: %w", adapter.Name(), err)
	}
	defer a.closeAdapter(adapter)
	srv.Ready()
	l.started("http://"+ln.Addr().String(), adapter.Name())
	if a.Listening != nil {
		a.Listening(ln.Addr().String())
	}

	pumped := make(chan error, 1)
	go func() { pumped <- a.pump(ctx, adapter, l.set, st, l.heard) }()
	select {
	case err = <-pumped:
	case err = <-served:
	}
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdown)
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}
