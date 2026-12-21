// Package kafka is the Kafka adapter: it reads the topics it is given
// from where they end when it starts, over a client for the Kafka
// protocol written from its documentation. It joins no consumer group
// and commits no offsets, so nothing is created on the cluster and
// there is nothing to remove.
package kafka

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

const (
	defaultPort = "9092"
	// handshake bounds each step of connecting: the dial, TLS, logging
	// in, and each question asked before listening starts.
	handshake = 10 * time.Second
	// queued is how many messages wait for Receive before the readers
	// stop taking more from the brokers.
	queued = 1024
	// batch is the most Receive hands over at once.
	batch = 100
	// A fetch waits on the broker for up to fetchWait when there is
	// nothing to read, and takes up to fetchBytes, partitionBytes of
	// them from any one partition.
	fetchWait      = 500 * time.Millisecond
	fetchBytes     = 16 << 20
	partitionBytes = 1 << 20
)

// Options says where the cluster is and what to listen to.
type Options struct {
	// Brokers are the addresses to find the cluster through, separated
	// by commas: host[:port], or tls://host[:port] for TLS.
	Brokers string
	// Topics are what to read. They must exist.
	Topics []string
	// Env reads the environment (KAFKA_USERNAME, KAFKA_PASSWORD,
	// KAFKA_SASL_MECHANISM, KAFKA_CA); nil is os.Getenv.
	Env func(string) string
	// Resume, when set, is where an earlier adapter stopped: this one
	// reads on from there, so nothing produced in between is missed.
	Resume *Position
}

// Position is where an adapter stopped reading: the next offset of each
// partition, and the messages it had read and not yet handed over.
type Position struct {
	offsets map[string]map[int32]int64
	pending []broker.Message
}

// Adapter listens on a Kafka cluster.
type Adapter struct {
	seeds      []string
	secure     bool
	roots      *x509.CertPool
	user, pass string
	mechanism  string
	topics     []string
	resume     *Position

	opened  bool
	stopped bool             // Close saw every reader end
	parts   []*partition     // every partition being read
	rest    []broker.Message // read, and not queued when the adapter closed
	guard   sync.Mutex
	conns   []*conn
	msgs    chan broker.Message
	quit    chan struct{} // closed by Close
	failed  chan struct{} // closed when a reader stops on an error
	err     error         // that error; read after failed
	failing sync.Once
	closing sync.Once
	running sync.WaitGroup
}

var _ broker.Adapter = (*Adapter)(nil)

// partition is one partition of a topic, and how far evic has read it.
type partition struct {
	topic  string
	id     int32
	offset int64
}

// New checks the options. It does not connect: Open does.
func New(o Options) (*Adapter, error) {
	env := o.Env
	if env == nil {
		env = os.Getenv
	}
	a := &Adapter{user: env("KAFKA_USERNAME"), pass: env("KAFKA_PASSWORD"), mechanism: strings.ToUpper(env("KAFKA_SASL_MECHANISM"))}
	var err error
	if a.seeds, a.secure, err = seeds(o.Brokers); err != nil {
		return nil, err
	}
	switch {
	case a.user == "" && (a.mechanism != "" || a.pass != ""):
		return nil, errors.New("KAFKA_PASSWORD or KAFKA_SASL_MECHANISM is set without KAFKA_USERNAME")
	case a.user != "" && a.mechanism == "":
		a.mechanism = plain
	}
	switch a.mechanism {
	case "", plain, scram256, scram512:
	default:
		return nil, fmt.Errorf("KAFKA_SASL_MECHANISM: %q is not one evic speaks: use %s, %s or %s", a.mechanism, plain, scram256, scram512)
	}
	if a.roots, err = roots(env("KAFKA_CA")); err != nil {
		return nil, err
	}
	if len(o.Topics) == 0 {
		return nil, errors.New("no topic was given")
	}
	for _, t := range o.Topics {
		if err := checkTopic(t); err != nil {
			return nil, err
		}
	}
	a.topics, a.resume = o.Topics, o.Resume
	return a, nil
}

// seeds reads the list of brokers. One scheme holds for all of them.
// Caution implements broker.Cautioner.
func (a *Adapter) Caution() string {
	if a.secure || a.mechanism == "" || !broker.Exposed(a.seeds...) {
		return ""
	}
	if a.mechanism == plain {
		return broker.PlaintextCaution("the Kafka password", "tls://host:port")
	}
	return ""
}

func seeds(list string) (addrs []string, secure bool, err error) {
	schemes := map[string]bool{}
	for _, entry := range strings.Split(list, ",") {
		scheme, rest, ok := strings.Cut(strings.TrimSpace(entry), "://")
		if !ok {
			scheme, rest = "kafka", scheme
		}
		if scheme != "kafka" && scheme != "tls" {
			return nil, false, fmt.Errorf("the scheme %q is not one evic speaks: give host:port, or tls://host:port", scheme)
		}
		schemes[scheme] = true
		host, port, err := net.SplitHostPort(rest)
		if err != nil {
			host, port = rest, defaultPort
		}
		if _, bad := strconv.ParseUint(port, 10, 16); bad != nil || host == "" || strings.ContainsAny(host, ":/@? ") {
			return nil, false, errors.New("not a Kafka address: want host:port or tls://host:port, separated by commas")
		}
		addrs = append(addrs, net.JoinHostPort(host, port))
	}
	if len(schemes) > 1 {
		return nil, false, errors.New("some brokers are tls:// and some are not: a cluster is one or the other")
	}
	return addrs, schemes["tls"], nil
}

// roots reads the CA certificates in a PEM file; no file means the
// machine's own.
func roots(file string) (*x509.CertPool, error) {
	if file == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(file) //nolint:gosec // the CA file the user named
	if err != nil {
		return nil, fmt.Errorf("KAFKA_CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("KAFKA_CA: %s holds no PEM certificate", file)
	}
	return pool, nil
}

// checkTopic holds a topic to Kafka's rules for a name.
func checkTopic(t string) error {
	if t == "" || t == "." || t == ".." || len(t) > 249 {
		return fmt.Errorf("the topic %q is not a name Kafka allows", t)
	}
	for _, c := range t {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return fmt.Errorf("the topic %q is not a name Kafka allows: letters, digits, dots, underscores and hyphens", t)
		}
	}
	return nil
}

// Name identifies the adapter.
func (*Adapter) Name() string { return "kafka" }

// Topics are what the adapter reads.
func (a *Adapter) Topics() []string { return a.topics }

// Open finds each topic's partitions and where they end, and starts
// reading from there: a message produced from then on is caught. Given
// a position to resume, it reads on from that instead.
func (a *Adapter) Open(ctx context.Context) error {
	a.opened = true
	var pending []broker.Message
	if a.resume != nil {
		pending = a.resume.pending
	}
	a.msgs = make(chan broker.Message, queued+len(pending))
	for _, m := range pending {
		a.msgs <- m
	}
	a.quit, a.failed = make(chan struct{}), make(chan struct{})
	// Ctrl-C while connecting closes the connections under whatever is
	// blocked on them.
	stop := context.AfterFunc(ctx, a.hangUp)
	defer stop()
	if err := a.open(ctx); err != nil {
		_ = a.Close(context.Background())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return nil
}

func (a *Adapter) open(ctx context.Context) error {
	seed, err := a.bootstrap(ctx)
	if err != nil {
		return err
	}
	brokers, byLeader, err := seed.partitions(a.topics)
	_ = seed.Close()
	if err != nil {
		return a.explain(seed.addr, err)
	}
	type reading struct {
		c     *conn
		parts []*partition
	}
	var readings []reading
	for id, parts := range byLeader {
		c, err := a.connect(ctx, brokers[id])
		if err != nil {
			return err
		}
		if fresh := a.placed(parts); len(fresh) > 0 {
			if err := c.latest(fresh); err != nil {
				return a.explain(c.addr, err)
			}
		}
		readings = append(readings, reading{c, parts})
		a.parts = append(a.parts, parts...)
	}
	for _, r := range readings {
		a.running.Add(1)
		go a.follow(r.c, r.parts)
	}
	return nil
}

// placed gives each partition the offset an earlier adapter stopped at,
// and returns those it has none for: they start where they end now.
func (a *Adapter) placed(parts []*partition) []*partition {
	if a.resume == nil {
		return parts
	}
	var fresh []*partition
	for _, p := range parts {
		offset, known := a.resume.offsets[p.topic][p.id]
		if !known {
			fresh = append(fresh, p)
			continue
		}
		p.offset = offset
	}
	return fresh
}

// Position is where the adapter stopped, for the one that replaces it.
// It is nil until Close has seen every reader end: before that the
// offsets are still moving.
func (a *Adapter) Position() *Position {
	if !a.stopped {
		return nil
	}
	pos := &Position{offsets: map[string]map[int32]int64{}}
	for _, p := range a.parts {
		if pos.offsets[p.topic] == nil {
			pos.offsets[p.topic] = map[int32]int64{}
		}
		pos.offsets[p.topic][p.id] = p.offset
	}
	for {
		select {
		case m := <-a.msgs:
			pos.pending = append(pos.pending, m)
			continue
		default:
		}
		break
	}
	pos.pending = append(pos.pending, a.rest...)
	return pos
}

// explain says which broker an error came from. One that hangs up on
// a question, when evic has not logged in, most likely wants it to.
func (a *Adapter) explain(addr string, err error) error {
	if a.mechanism == "" && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
		return fmt.Errorf("%s: the broker hung up: it may want a username and password (KAFKA_USERNAME, KAFKA_PASSWORD)", addr)
	}
	return fmt.Errorf("%s: %w", addr, err)
}

// bootstrap connects to the first broker of the list that answers.
func (a *Adapter) bootstrap(ctx context.Context) (*conn, error) {
	var first error
	for _, addr := range a.seeds {
		c, err := a.connect(ctx, addr)
		if err == nil {
			return c, nil
		}
		if first == nil {
			first = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, first
}

// connect dials one broker, turns on TLS when asked, checks that it is
// a broker evic can talk to, and logs in.
func (a *Adapter) connect(ctx context.Context, addr string) (*conn, error) {
	dialer := net.Dialer{Timeout: handshake}
	raw, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	c := &conn{Conn: raw, addr: addr}
	a.guard.Lock()
	a.conns = append(a.conns, c)
	a.guard.Unlock()
	if a.secure {
		host, _, _ := net.SplitHostPort(addr)
		secured := tls.Client(raw, &tls.Config{ServerName: host, RootCAs: a.roots, MinVersion: tls.VersionTLS12})
		_ = raw.SetDeadline(time.Now().Add(handshake))
		if err := secured.Handshake(); err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("%s: TLS: %w", addr, err)
		}
		c.Conn = secured
	}
	c.br = bufio.NewReader(c.Conn)
	if err := c.greet(a.secure); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("%s: %w", addr, err)
	}
	if a.mechanism != "" {
		if err := c.login(a.mechanism, a.user, a.pass); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("%s: %w", addr, err)
		}
	}
	return c, nil
}

// greet asks the broker which requests it takes, which also shows
// whether it is a broker at all.
func (c *conn) greet(secure bool) error {
	r, err := c.call(apiVersions, nil, handshake)
	if err != nil {
		if secure {
			return fmt.Errorf("what answered is not a Kafka broker: %w", err)
		}
		return fmt.Errorf("what answered is not a Kafka broker, or it expects TLS (tls://host:port): %w", err)
	}
	if code := r.int16(); code != 0 {
		return problem(code)
	}
	offered := map[int16][2]int16{}
	for n := r.count(); n > 0 && r.err == nil; n-- {
		api := r.int16()
		offered[api] = [2]int16{r.int16(), r.int16()}
	}
	if r.err != nil {
		return errors.New("what answered is not a Kafka broker")
	}
	for _, api := range []int16{apiMetadata, apiListOffsets, apiFetch} {
		if have, ok := offered[api]; !ok || versions[api] < have[0] || versions[api] > have[1] {
			return errors.New("it does not take the requests evic makes: evic needs a broker's own listener, on Kafka 0.11 or later")
		}
	}
	return nil
}

// partitions asks where the topics' partitions are: the address of each
// broker, and the partitions each one leads.
func (c *conn) partitions(topics []string) (map[int32]string, map[int32][]*partition, error) {
	var w writer
	w.int32(int32(len(topics))) //nolint:gosec // a handful of topics
	for _, t := range topics {
		w.str(t)
	}
	w.int8(0) // do not create a topic that is not there
	r, err := c.call(apiMetadata, w.b, handshake)
	if err != nil {
		return nil, nil, err
	}
	r.int32() // throttling
	brokers, err := readBrokers(r)
	if err != nil {
		return nil, nil, err
	}
	r.str()   // the cluster's ID
	r.int32() // the controller
	byLeader := map[int32][]*partition{}
	for n := r.count(); n > 0 && r.err == nil; n-- {
		code, topic := r.int16(), r.str()
		r.take(1) // whether the topic is Kafka's own
		if code != 0 {
			return nil, nil, fmt.Errorf("the topic %s: %w", topic, problem(code))
		}
		for m := r.count(); m > 0 && r.err == nil; m-- {
			code, id, leader := r.int16(), r.int32(), r.int32()
			for range 2 { // the replicas, and those in sync
				r.take(4 * r.count())
			}
			if _, known := brokers[leader]; code != 0 || !known {
				return nil, nil, fmt.Errorf("the topic %s: partition %d has no leader just now", topic, id)
			}
			byLeader[leader] = append(byLeader[leader], &partition{topic: topic, id: id})
		}
	}
	if r.err != nil {
		return nil, nil, r.err
	}
	if len(byLeader) == 0 {
		return nil, nil, errors.New("the topics have no partitions")
	}
	return brokers, byLeader, nil
}

// grouped writes the partitions topic by topic, as requests list them,
// each one's fields written by its.
func grouped(w *writer, parts []*partition, its func(*partition)) {
	byTopic := map[string][]*partition{}
	for _, p := range parts {
		byTopic[p.topic] = append(byTopic[p.topic], p)
	}
	names := make([]string, 0, len(byTopic))
	for name := range byTopic {
		names = append(names, name)
	}
	sort.Strings(names)
	w.int32(int32(len(names))) //nolint:gosec // a handful of topics
	for _, name := range names {
		w.str(name)
		w.int32(int32(len(byTopic[name]))) //nolint:gosec // a topic's partitions
		for _, p := range byTopic[name] {
			w.int32(p.id)
			its(p)
		}
	}
}

// find picks out the partition a response names.
func find(parts []*partition, topic string, id int32) *partition {
	for _, p := range parts {
		if p.topic == topic && p.id == id {
			return p
		}
	}
	return nil
}

// latest sets each partition's offset to where it ends now.
func (c *conn) latest(parts []*partition) error {
	var w writer
	w.int32(-1) // evic is a consumer, not a replica
	grouped(&w, parts, func(*partition) { w.int64(-1) })
	r, err := c.call(apiListOffsets, w.b, handshake)
	if err != nil {
		return err
	}
	found := 0
	for n := r.count(); n > 0 && r.err == nil; n-- {
		topic := r.str()
		for m := r.count(); m > 0 && r.err == nil; m-- {
			id, code := r.int32(), r.int16()
			r.int64() // the timestamp
			offset := r.int64()
			if code != 0 {
				return fmt.Errorf("the topic %s: %w", topic, problem(code))
			}
			if p := find(parts, topic, id); p != nil {
				p.offset = offset
				found++
			}
		}
	}
	if r.err != nil {
		return r.err
	}
	if found != len(parts) {
		return errors.New("the broker did not say where every partition ends")
	}
	return nil
}

// fetch asks for what has been produced past each partition's offset,
// waiting on the broker a while when there is nothing. What it read
// before an error is returned with the error: the offsets have moved
// past it.
func (c *conn) fetch(parts []*partition) ([]broker.Message, error) {
	var w writer
	w.int32(-1) // evic is a consumer, not a replica
	w.int32(int32(fetchWait / time.Millisecond))
	w.int32(1) // answer as soon as there is anything
	w.int32(fetchBytes)
	w.int8(0) // read what is written, committed or not
	grouped(&w, parts, func(p *partition) {
		w.int64(p.offset)
		w.int32(partitionBytes)
	})
	r, err := c.call(apiFetch, w.b, fetchWait+3*handshake)
	if err != nil {
		return nil, fmt.Errorf("the connection to the broker %s ended: %w", c.addr, err)
	}
	r.int32() // throttling
	now := time.Now()
	var out []broker.Message
	var spent budget
	for n := r.count(); n > 0 && r.err == nil; n-- {
		topic := r.str()
		for m := r.count(); m > 0 && r.err == nil; m-- {
			id, code := r.int32(), r.int16()
			r.take(16) // the high watermark and the last stable offset
			r.take(16 * r.count())
			records := r.bytes()
			if code != 0 {
				return out, fmt.Errorf("the topic %s: %w", topic, problem(code))
			}
			p := find(parts, topic, id)
			if p == nil || r.err != nil {
				continue
			}
			msgs, err := readBatches(records, p, now, &spent)
			out = append(out, msgs...)
			if err != nil {
				return out, err
			}
		}
	}
	return out, r.err
}

// follow reads one broker's partitions until the adapter closes or
// something fails.
func (a *Adapter) follow(c *conn, parts []*partition) {
	defer a.running.Done()
	for {
		msgs, err := c.fetch(parts)
		for i, m := range msgs {
			select {
			case a.msgs <- m:
			case <-a.quit:
				a.guard.Lock()
				a.rest = append(a.rest, msgs[i:]...)
				a.guard.Unlock()
				return
			}
		}
		if err != nil {
			a.failing.Do(func() {
				a.err = err
				close(a.failed)
			})
			return
		}
		select {
		case <-a.quit:
			return
		default:
		}
	}
}

// Receive blocks until messages arrive or ctx ends. A connection
// ending is fatal to this adapter; with --reconnect another takes over
// from its Position.
func (a *Adapter) Receive(ctx context.Context) ([]broker.Message, error) {
	var first broker.Message
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case first = <-a.msgs:
	case <-a.failed:
		// Hand over what arrived before the end, then report it.
		select {
		case first = <-a.msgs:
		default:
			return nil, a.err
		}
	}
	out := []broker.Message{first}
	for len(out) < batch {
		select {
		case m := <-a.msgs:
			out = append(out, m)
		default:
			return out, nil
		}
	}
	return out, nil
}

// hangUp closes every connection.
func (a *Adapter) hangUp() {
	a.guard.Lock()
	defer a.guard.Unlock()
	for _, c := range a.conns {
		_ = c.Close()
	}
}

// Close ends the connections. It is idempotent, and safe before Open.
func (a *Adapter) Close(ctx context.Context) error {
	if !a.opened {
		return nil
	}
	a.closing.Do(func() {
		close(a.quit)
		a.hangUp()
	})
	stopped := make(chan struct{})
	go func() {
		a.running.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
		a.stopped = true
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// readBrokers reads the brokers a metadata answer names, by id.
func readBrokers(r *reader) (map[int32]string, error) {
	n := r.count()
	if n > maxBrokers {
		return nil, fmt.Errorf("the broker names %d brokers, more than the %d evic will keep", n, maxBrokers)
	}
	brokers := map[int32]string{}
	for ; n > 0 && r.err == nil; n-- {
		id, host, port := r.int32(), r.str(), r.int32()
		r.str() // the rack
		brokers[id] = net.JoinHostPort(host, strconv.Itoa(int(port)))
	}
	return brokers, nil
}

// maxBrokers is the most brokers a cluster's metadata may name. A
// count is all a hostile answer needs to have a map built of millions.
const maxBrokers = 10_000
