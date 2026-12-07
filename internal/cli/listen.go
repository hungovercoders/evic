// What serve and tail share: an adapter, opened and closed around a loop
// that reads each message as an event, validates it and keeps it.

package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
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
		return nil, usagef("--contracts: %v", err)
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
			return fmt.Errorf("%s: %w", adapter.Name(), err)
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

// listening is one run of serve or tail.
type listening struct {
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
	ctx, stop := a.context()
	defer stop()

	adapter := webhook.New()
	st := store.New(l.buffer)
	srv := &server.Server{Store: st, Version: Version, Adapter: adapter.Name(), Ingest: adapter.Handler()}
	ln, err := net.Listen("tcp", l.addr)
	if err != nil {
		return usagef("--addr: %v", err)
	}
	httpServer := &http.Server{Handler: l.routes(srv.Handler()), ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(ln) }()

	if err := adapter.Open(ctx); err != nil {
		_ = httpServer.Close()
		return fmt.Errorf("%s: %w", adapter.Name(), err)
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
