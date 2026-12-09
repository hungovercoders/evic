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
	"strings"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/eventbridge"
	"github.com/hungovercoders/evic/internal/broker/kafka"
	"github.com/hungovercoders/evic/internal/broker/nats"
	"github.com/hungovercoders/evic/internal/broker/rabbitmq"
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
func (a *App) pump(ctx context.Context, adapter broker.Adapter, set *contracts.Set, st *store.Store, heard func(store.Record), skipped func(error)) error {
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
				skipped(err)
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

// source says where events come from: an EventBridge bus, a NATS server,
// a Kafka cluster, a RabbitMQ broker, or deliveries over HTTP when none
// is named.
type source struct {
	bus      string
	pattern  string   // a file holding an EventBridge event pattern
	nats     string   // a NATS server's address
	subjects []string // the NATS subjects to listen on; none is all of them
	kafka    string   // a Kafka cluster's brokers
	topics   []string // the Kafka topics to read
	rabbit   string   // a RabbitMQ broker's address
	exchange []string // the RabbitMQ exchanges to bind to
	keys     []string // the binding keys; none is "#"
}

// what names the source for the line tail prints when it starts. It
// leaves the NATS and RabbitMQ addresses out: they may hold a password.
func (s source) what(url string) string {
	switch {
	case s.rabbit != "":
		return "RabbitMQ " + strings.Join(s.exchange, " ")
	case s.bus != "":
		return "the bus " + s.bus
	case s.kafka != "":
		return "Kafka " + strings.Join(s.topics, " ")
	case s.nats != "":
		subjects := s.subjects
		if len(subjects) == 0 {
			subjects = []string{">"}
		}
		return "NATS " + strings.Join(subjects, " ")
	}
	return url + "/v1/ingest"
}

// natsAdapter builds the adapter for --nats.
func (s source) natsAdapter() (broker.Adapter, http.Handler, error) {
	switch {
	case s.bus != "":
		return nil, nil, usagef(CodeNATS, "a bus and --nats were both given: evic listens to one or the other")
	case s.pattern != "":
		return nil, nil, usagef(CodePattern, "--pattern filters an EventBridge bus: with --nats, choose with --subject")
	}
	server, err := nats.New(nats.Options{URL: s.nats, Subjects: s.subjects, Version: Version})
	if err != nil {
		return nil, nil, usagef(CodeNATS, "--nats: %v", err)
	}
	return server, nil, nil
}

// rabbitAdapter builds the adapter for --rabbitmq.
func (s source) rabbitAdapter() (broker.Adapter, http.Handler, error) {
	switch {
	case s.bus != "" || s.nats != "" || s.kafka != "":
		return nil, nil, usagef(CodeRabbitMQ, "--rabbitmq was given with a bus, --nats or --kafka: evic listens to one of them")
	case s.pattern != "":
		return nil, nil, usagef(CodePattern, "--pattern filters an EventBridge bus: with --rabbitmq, choose with --routing-key")
	case len(s.subjects) > 0 || len(s.topics) > 0:
		return nil, nil, usagef(CodeRabbitMQ, "--subject and --topic choose on NATS and Kafka: with --rabbitmq, choose with --exchange and --routing-key")
	case len(s.exchange) == 0:
		return nil, nil, usagef(CodeRabbitMQ, "--rabbitmq needs to know what to listen to: give --exchange as well")
	}
	rabbit, err := rabbitmq.New(rabbitmq.Options{URL: s.rabbit, Exchanges: s.exchange, Keys: s.keys, Version: Version})
	if err != nil {
		return nil, nil, usagef(CodeRabbitMQ, "--rabbitmq: %v", err)
	}
	return rabbit, nil, nil
}

// kafkaAdapter builds the adapter for --kafka.
func (s source) kafkaAdapter() (broker.Adapter, http.Handler, error) {
	switch {
	case s.bus != "" || s.nats != "":
		return nil, nil, usagef(CodeKafka, "--kafka was given with a bus or --nats: evic listens to one of them")
	case s.pattern != "":
		return nil, nil, usagef(CodePattern, "--pattern filters an EventBridge bus: with --kafka, choose with --topic")
	case len(s.subjects) > 0:
		return nil, nil, usagef(CodeKafka, "--subject chooses NATS subjects: with --kafka, choose with --topic")
	case len(s.topics) == 0:
		return nil, nil, usagef(CodeKafka, "--kafka needs to know what to read: give --topic as well")
	}
	cluster, err := kafka.New(kafka.Options{Brokers: s.kafka, Topics: s.topics})
	if err != nil {
		return nil, nil, usagef(CodeKafka, "--kafka: %v", err)
	}
	return cluster, nil, nil
}

// adapter builds the source's adapter, and the handler for POST
// /v1/ingest when it has one.
func (s source) adapter() (broker.Adapter, http.Handler, error) {
	if s.rabbit != "" {
		return s.rabbitAdapter()
	}
	if len(s.exchange) > 0 || len(s.keys) > 0 {
		return nil, nil, usagef(CodeRabbitMQ, "--exchange and --routing-key choose on RabbitMQ: give --rabbitmq as well")
	}
	if s.kafka != "" {
		return s.kafkaAdapter()
	}
	if len(s.topics) > 0 {
		return nil, nil, usagef(CodeKafka, "--topic chooses Kafka topics: give --kafka as well")
	}
	if s.nats != "" {
		return s.natsAdapter()
	}
	if len(s.subjects) > 0 {
		return nil, nil, usagef(CodeNATS, "--subject chooses NATS subjects: give --nats as well")
	}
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
	// skipped is told about a message evic could not read; nil says so
	// on stderr.
	skipped func(error)
	// ctx, when set, ends the run when it ends, as well as Ctrl-C.
	ctx context.Context
	// publish, when set, runs beside the listening once events will be
	// caught, until its context ends: the demo's made-up service.
	publish func(ctx context.Context, url string)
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
	if l.ctx != nil {
		defer context.AfterFunc(l.ctx, stop)()
	}
	if l.skipped == nil {
		l.skipped = func(err error) { fmt.Fprintf(a.Stderr, "skipped a message: %v\n", err) }
	}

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
	if l.publish != nil {
		go l.publish(ctx, "http://"+ln.Addr().String())
	}
	if a.Listening != nil {
		a.Listening(ln.Addr().String())
	}

	pumped := make(chan error, 1)
	go func() { pumped <- a.pump(ctx, adapter, l.set, st, l.heard, l.skipped) }()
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
