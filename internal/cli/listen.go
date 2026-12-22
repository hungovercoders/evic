// What serve and tail share: an adapter, opened and closed around a loop
// that reads each message as an event, validates it and keeps it.

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/cloudflare"
	"github.com/hungovercoders/evic/internal/broker/eventbridge"
	"github.com/hungovercoders/evic/internal/broker/kafka"
	"github.com/hungovercoders/evic/internal/broker/nats"
	"github.com/hungovercoders/evic/internal/broker/rabbitmq"
	"github.com/hungovercoders/evic/internal/broker/sns"
	"github.com/hungovercoders/evic/internal/broker/webhook"
	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/envelope"
	"github.com/hungovercoders/evic/internal/safetext"
	"github.com/hungovercoders/evic/internal/server"
	"github.com/hungovercoders/evic/internal/store"
	"github.com/spf13/cobra"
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

// The waits between attempts to reconnect: the first, and the longest
// it doubles up to.
const (
	retryFirst = 250 * time.Millisecond
	retryMost  = 5 * time.Second
)

// pump moves events from the adapter into the store until ctx ends,
// telling heard about each one. A message evic cannot read is reported
// and skipped: one bad event must not end a test run. It returns the
// adapter's own error when listening stops, and nil when ctx ended.
func (a *App) pump(ctx context.Context, adapter broker.Adapter, set *contracts.Set, st *store.Store, heard func(store.Record), skipped func(error)) error {
	for {
		msgs, err := adapter.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		for _, m := range msgs {
			ev, err := envelope.Read(m)
			if err != nil {
				skipped(err)
				continue
			}
			valid, problems := set.ValidateEvent(ev.Type, ev.Data, ev.CloudEvent)
			ev.CloudEvent = nil // held to its contract, and not kept: the store has its parts
			heard(st.Add(ev, valid, problems))
		}
	}
}

// link is the adapter a run is listening with, which --reconnect
// replaces when its connection ends.
type link struct {
	mu      sync.Mutex
	adapter broker.Adapter
}

func (k *link) get() broker.Adapter {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.adapter
}

func (k *link) set(adapter broker.Adapter) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.adapter = adapter
}

// follow pumps events until ctx ends. When the adapter stops and
// --reconnect was given, it opens another in its place and carries on,
// with the store told of the stretch nothing was heard in; otherwise,
// or when that takes longer than --reconnect allows, the run is over.
func (a *App) follow(ctx context.Context, l listening, k *link, st *store.Store, srv *server.Server) error {
	for {
		adapter := k.get()
		err := a.pump(ctx, adapter, l.set, st, l.heard, l.skipped)
		if err == nil {
			return nil
		}
		if l.reconnect <= 0 {
			return failf(CodeListen, "%s: %w", adapter.Name(), err)
		}
		lost := time.Now()
		st.Lost(lost)
		srv.Away(true)
		l.lost(adapter.Name(), err)
		resumed, failed := a.reopen(ctx, l, k, lost.Add(l.reconnect))
		if ctx.Err() != nil {
			return nil
		}
		if failed != nil {
			return failf(CodeListen, "%s: %w; reconnecting for %s did not bring it back: %w", adapter.Name(), err, l.reconnect, failed)
		}
		back := time.Now()
		if resumed {
			st.Resumed()
		} else {
			st.Recovered(back)
		}
		srv.Away(false)
		l.back(adapter.Name(), back.Sub(lost), resumed)
	}
}

// reopen closes the link's adapter and opens another like it, trying
// until the deadline. It reports whether the new one took up where the
// old one stopped, which Kafka can: its offsets say where that was.
func (a *App) reopen(ctx context.Context, l listening, k *link, deadline time.Time) (resumed bool, err error) {
	old := k.get()
	a.closeAdapter(old)
	from := l.source
	if cluster, ok := old.(*kafka.Adapter); ok {
		from.resume = cluster.Position()
	}
	for wait := retryFirst; ; wait = min(wait*2, retryMost) {
		next, _, err := from.adapter()
		if err != nil {
			return false, err
		}
		attempt, cancel := context.WithDeadline(ctx, deadline)
		err = next.Open(attempt)
		cancel()
		if err == nil {
			k.set(next)
			return from.resume != nil, nil
		}
		if ctx.Err() != nil || time.Now().Add(wait).After(deadline) {
			return false, err
		}
		select {
		case <-ctx.Done():
			return false, err
		case <-time.After(wait):
		}
	}
}

// sayLost and sayBack are what serve and tail print, on stderr, when the
// connection ends and when it is back.
func (a *App) sayLost(adapter string, err error) {
	if a.json {
		_ = json.NewEncoder(a.Stderr).Encode(map[string]any{"reconnecting": true, "adapter": adapter, "reason": err.Error()})
		return
	}
	fmt.Fprintf(a.Stderr, "evic: %s: %s; reconnecting\n", adapter, safetext.Text(err.Error()))
}

func (a *App) sayBack(adapter string, away time.Duration, resumed bool) {
	away = away.Round(time.Millisecond)
	if a.json {
		_ = json.NewEncoder(a.Stderr).Encode(map[string]any{"reconnected": true, "adapter": adapter, "away": away.String(), "missed": !resumed})
		return
	}
	if resumed {
		fmt.Fprintf(a.Stderr, "evic: %s: listening again after %s, from where it stopped: nothing was missed\n", adapter, away)
		return
	}
	fmt.Fprintf(a.Stderr, "evic: %s: listening again after %s; events published meanwhile were not heard\n", adapter, away)
}

// closeAdapter removes what the adapter created, on a context of its own:
// the run's is already cancelled.
func (a *App) closeAdapter(adapter broker.Adapter) {
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	if err := adapter.Close(ctx); err != nil {
		fmt.Fprintf(a.Stderr, "evic: cleaning up %s: %s\n", adapter.Name(), safetext.Text(err.Error()))
	}
}

// source says where events come from: an EventBridge bus, an SNS topic,
// a NATS server, a Kafka cluster, a RabbitMQ broker, a Cloudflare Queue,
// or deliveries over HTTP when none is named.
type source struct {
	bus      string
	pattern  string   // a file holding an EventBridge event pattern
	sns      string   // an SNS topic's ARN
	nats     string   // a NATS server's address
	subjects []string // the NATS subjects to listen on; none is all of them
	kafka    string   // a Kafka cluster's brokers
	topics   []string // the Kafka topics to read
	rabbit   string   // a RabbitMQ broker's address
	exchange []string // the RabbitMQ exchanges to bind to
	keys     []string // the binding keys; none is "#"
	cfqueue  string   // a Cloudflare Queue's name or ID
	// resume is where an earlier Kafka adapter stopped, for the one
	// that replaces it.
	resume *kafka.Position
}

// named refuses a source given with nothing in it, as an unset variable
// leaves it (--nats "$NATS_URL"): read as not given, that would listen
// for deliveries over HTTP and hear nothing, without a word.
func named(cmd *cobra.Command, args []string) error {
	for _, flag := range []string{"bus", "sns", "nats", "kafka", "rabbitmq", "cloudflare-queue"} {
		if f := cmd.Flags().Lookup(flag); f != nil && f.Changed && f.Value.String() == "" {
			return usagef(CodeFlag, "--%s was given an empty value: name what to listen on, or leave the flag out", flag)
		}
	}
	if len(args) > 0 && args[0] == "" {
		return usagef(CodeFlag, "the bus was given as an empty name: name it, or leave it out")
	}
	return nil
}

// reconnects reports whether the source has a connection to lose:
// NATS, Kafka and RabbitMQ. Deliveries over HTTP have none, and the
// EventBridge, SNS and Cloudflare adapters poll, and try a failed poll
// again themselves.
func (s source) reconnects() bool {
	return s.nats != "" || s.kafka != "" || s.rabbit != ""
}

// what names the source for the line tail prints when it starts. It
// leaves the NATS and RabbitMQ addresses out: they may hold a password.
func (s source) what(url string) string {
	switch {
	case s.cfqueue != "":
		return "the Cloudflare queue " + s.cfqueue
	case s.rabbit != "":
		return "RabbitMQ " + strings.Join(s.exchange, " ")
	case s.bus != "":
		return "the bus " + s.bus
	case s.sns != "":
		return "the topic " + s.sns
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

// cloudflareAdapter builds the adapter for --cloudflare-queue.
func (s source) cloudflareAdapter() (broker.Adapter, http.Handler, error) {
	switch {
	case s.bus != "" || s.sns != "" || s.nats != "" || s.kafka != "" || s.rabbit != "":
		return nil, nil, usagef(CodeCloudflare, "--cloudflare-queue was given with a bus, --sns, --nats, --kafka or --rabbitmq: evic listens to one of them")
	case s.pattern != "":
		return nil, nil, usagef(CodePattern, "--pattern filters an EventBridge bus: with --cloudflare-queue, every message on the queue is caught")
	case len(s.subjects) > 0 || len(s.topics) > 0 || len(s.exchange) > 0 || len(s.keys) > 0:
		return nil, nil, usagef(CodeCloudflare, "--subject, --topic, --exchange and --routing-key choose on other buses: --cloudflare-queue names the one queue to listen to")
	}
	queue, err := cloudflare.New(cloudflare.Options{Queue: s.cfqueue})
	if err != nil {
		return nil, nil, usagef(CodeCloudflare, "--cloudflare-queue: %v", err)
	}
	return queue, nil, nil
}

// snsAdapter builds the adapter for --sns.
func (s source) snsAdapter() (broker.Adapter, http.Handler, error) {
	switch {
	case s.bus != "" || s.nats != "" || s.kafka != "" || s.rabbit != "":
		return nil, nil, usagef(CodeSNS, "--sns was given with a bus, --nats, --kafka or --rabbitmq: evic listens to one of them")
	case s.pattern != "":
		return nil, nil, usagef(CodePattern, "--pattern filters an EventBridge bus: with --sns, every message on the topic is caught")
	case len(s.subjects) > 0 || len(s.topics) > 0 || len(s.exchange) > 0 || len(s.keys) > 0:
		return nil, nil, usagef(CodeSNS, "--subject, --topic, --exchange and --routing-key choose on other buses: --sns names the one topic to listen to")
	}
	if _, _, err := sns.Check(s.sns); err != nil {
		return nil, nil, usagef(CodeSNS, "--sns: %v", err)
	}
	topic, err := sns.New(sns.Options{Topic: s.sns})
	if err != nil {
		return nil, nil, failf(CodeAWS, "sns: %w", err)
	}
	return topic, nil, nil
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
	cluster, err := kafka.New(kafka.Options{Brokers: s.kafka, Topics: s.topics, Resume: s.resume})
	if err != nil {
		return nil, nil, usagef(CodeKafka, "--kafka: %v", err)
	}
	return cluster, nil, nil
}

// adapter builds the source's adapter, and the handler for POST
// /v1/ingest when it has one.
func (s source) adapter() (broker.Adapter, http.Handler, error) {
	switch {
	case s.cfqueue != "":
		return s.cloudflareAdapter()
	case s.sns != "":
		return s.snsAdapter()
	}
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
			return nil, nil, usagef(CodePattern, "--pattern filters a bus: give --bus as well, or the bus's name to evic tail")
		}
		hook := webhook.New()
		return hook, hook.Handler(), nil
	}
	return s.busAdapter()
}

// busAdapter builds the adapter for an EventBridge bus.
func (s source) busAdapter() (broker.Adapter, http.Handler, error) {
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
	// reconnect is how long to keep trying to listen again when the
	// connection to the bus ends; zero is not at all.
	reconnect time.Duration
	// lost is told when the connection ended and why, and back when
	// evic is listening again, how long it was away and whether it took
	// up where it stopped; nil says so on stderr.
	lost func(adapter string, err error)
	back func(adapter string, away time.Duration, resumed bool)
	// ctx, when set, ends the run when it ends, as well as Ctrl-C.
	ctx context.Context
	// publish, when set, runs beside the listening once events will be
	// caught, until its context ends: the demo's made-up service.
	publish func(ctx context.Context, url string)
}

// reconnectable holds --reconnect to a length of time, and to a source
// that has a connection to make again.
func (l listening) reconnectable() error {
	switch {
	case l.reconnect < 0:
		return usagef(CodeFlag, "--reconnect must be a length of time such as 30s, not less than none")
	case l.reconnect > 0 && !l.source.reconnects():
		return usagef(CodeFlag, "--reconnect is for --nats, --kafka and --rabbitmq, which have a connection to lose")
	}
	return nil
}

// caution says what an adapter has to say before it listens.
func (a *App) caution(adapter broker.Adapter) {
	if c, ok := adapter.(broker.Cautioner); ok && c.Caution() != "" {
		fmt.Fprintf(a.Stderr, "evic: warning: %s\n", c.Caution())
	}
}

// listen opens the adapter, serves HTTP and pumps events until the
// context ends (Ctrl-C) or something fails, then cleans up.
func (a *App) listen(l listening) error {
	if err := l.reconnectable(); err != nil {
		return err
	}
	adapter, ingest, err := l.source.adapter()
	if err != nil {
		return err
	}
	a.caution(adapter)
	ctx, stop := a.context()
	defer stop()
	if l.ctx != nil {
		defer context.AfterFunc(l.ctx, stop)()
	}
	if l.skipped == nil {
		l.skipped = func(err error) { fmt.Fprintf(a.Stderr, "skipped a message: %s\n", safetext.Text(err.Error())) }
	}
	if l.lost == nil {
		l.lost, l.back = a.sayLost, a.sayBack
	}

	st := store.New(l.buffer)
	srv := &server.Server{Store: st, Version: Version, Adapter: adapter.Name(), Ingest: ingest}
	ln, err := net.Listen("tcp", l.addr)
	if err != nil {
		return usagef(CodeAddr, "--addr: %v", err)
	}
	tcp, _ := ln.Addr().(*net.TCPAddr)
	httpServer := &http.Server{
		Handler: server.Guard(l.routes(srv.Handler()), tcp != nil && tcp.IP.IsLoopback(), allowedHosts()...),
		// A request is read within these, however slowly it is sent, and
		// a connection nobody is using is closed. Nothing bounds the
		// answer: an absent window holds one for minutes.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(ln) }()

	if err := adapter.Open(ctx); err != nil {
		_ = httpServer.Close()
		if ctx.Err() != nil {
			return nil // interrupted while opening; Open has cleaned up
		}
		return failf(CodeOpen, "%s: %w", adapter.Name(), err)
	}
	k := &link{adapter: adapter}
	defer func() { a.closeAdapter(k.get()) }()
	srv.Ready()
	l.started("http://"+ln.Addr().String(), adapter.Name())
	if l.publish != nil {
		go l.publish(ctx, "http://"+ln.Addr().String())
	}
	if a.Listening != nil {
		a.Listening(ln.Addr().String())
	}

	pumped := make(chan error, 1)
	go func() { pumped <- a.follow(ctx, l, k, st, srv) }()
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

// allowedHosts is the names in EVIC_ALLOWED_HOSTS, separated by commas:
// those evic answers to besides the ones no web page could own.
func allowedHosts() []string {
	return strings.Split(os.Getenv("EVIC_ALLOWED_HOSTS"), ",")
}
