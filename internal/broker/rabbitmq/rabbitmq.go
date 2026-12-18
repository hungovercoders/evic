// Package rabbitmq is the RabbitMQ adapter: a queue of evic's own bound
// to one or more exchanges, over a client for AMQP 0-9-1 written from
// its specification. The queue is exclusive to the connection and the
// broker deletes it when the connection ends, so there is nothing to
// remove and no other consumer loses a message to evic.
package rabbitmq

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

const (
	plainPort  = "5672"
	securePort = "5671"
	// handshake bounds connecting: the dial, TLS, logging in, and the
	// queue, its bindings and the consumer being in place.
	handshake = 10 * time.Second
	// goodbye is how long the broker gets to acknowledge evic closing
	// the connection before evic hangs up anyway.
	goodbye = 2 * time.Second
	// heartbeat is the longest evic lets the connection sit silent
	// before each side sends a heartbeat; the broker may ask for less.
	heartbeat = 30
	// firstFrames bounds a frame before the two sides have agreed a
	// size: the broker's description of itself is a few kilobytes.
	firstFrames = 1 << 20
	// defaultFrames is the frame size evic asks for when the broker
	// sets no limit.
	defaultFrames = 131072
	// queued is how many messages wait for Receive before the reader
	// stops taking more from the broker.
	queued = 1024
	// batch is the most Receive hands over at once.
	batch = 100
	// largest is the biggest message RabbitMQ can be configured to
	// take; a header that claims more is not one to allocate for.
	largest = 512 << 20
	// channel is the one channel evic opens.
	channel = 1
)

// Options says where the broker is and what to listen to.
type Options struct {
	// URL is amqp://host[:port][/vhost] or amqps://host[:port][/vhost],
	// with an optional user:password@ before the host. A bare
	// host[:port] is read as amqp://.
	URL string
	// Exchanges are what to bind evic's queue to; at least one.
	Exchanges []string
	// Keys are the binding keys, each used with every exchange; none
	// means "#", which is everything on a topic exchange.
	Keys []string
	// Env reads the environment (RABBITMQ_USER, RABBITMQ_PASSWORD,
	// RABBITMQ_CA); nil is os.Getenv.
	Env func(string) string
	// Version is sent to the broker as the client's version.
	Version string
}

// Adapter listens on a RabbitMQ broker.
type Adapter struct {
	host, port, vhost string
	secure            bool
	user, pass        string
	roots             *x509.CertPool
	exchanges, keys   []string
	version           string

	conn    net.Conn
	br      *bufio.Reader
	writing sync.Mutex
	frames  uint32        // the largest frame agreed
	beat    time.Duration // how often each side must be heard from; 0 is never
	msgs    chan broker.Message
	done    chan struct{} // closed when the reader has stopped
	err     error         // why the reader stopped; read after done
	closing sync.Once
}

var _ broker.Adapter = (*Adapter)(nil)

// New checks the options. It does not connect: Open does.
func New(o Options) (*Adapter, error) {
	env := o.Env
	if env == nil {
		env = os.Getenv
	}
	raw := o.URL
	if !strings.Contains(raw, "://") {
		raw = "amqp://" + raw
	}
	// A URL that does not parse is not echoed: it may hold a password.
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" {
		return nil, errors.New("not a RabbitMQ address: want amqp://host:port/vhost or amqps://host:port/vhost")
	}
	a := &Adapter{host: u.Hostname(), port: u.Port(), version: o.Version, user: "guest", pass: "guest"}
	switch u.Scheme {
	case "amqp":
	case "amqps":
		a.secure = true
	default:
		return nil, fmt.Errorf("the scheme %q is not one evic speaks: use amqp:// or amqps://", u.Scheme)
	}
	if a.port == "" {
		a.port = plainPort
		if a.secure {
			a.port = securePort
		}
	}
	// The virtual host is the path without its first slash, and "/" when
	// there is none; /%2f spells that default out.
	if a.vhost = strings.TrimPrefix(u.Path, "/"); a.vhost == "" {
		a.vhost = "/"
	}
	if name := env("RABBITMQ_USER"); name != "" {
		a.user, a.pass = name, env("RABBITMQ_PASSWORD")
	}
	if u.User != nil {
		a.user = u.User.Username()
		a.pass, _ = u.User.Password()
	}
	if a.roots, err = roots(env("RABBITMQ_CA")); err != nil {
		return nil, err
	}
	a.exchanges, a.keys = o.Exchanges, o.Keys
	if len(a.keys) == 0 {
		a.keys = []string{"#"}
	}
	return a, a.check()
}

// check holds every name evic sends to AMQP's limit of 255 bytes.
func (a *Adapter) check() error {
	if len(a.exchanges) == 0 {
		return errors.New("no exchange to bind to")
	}
	for _, name := range a.exchanges {
		if name == "" {
			return errors.New("an exchange has no name: the default exchange cannot be bound to")
		}
	}
	for what, names := range map[string][]string{"exchange": a.exchanges, "routing key": a.keys, "virtual host": {a.vhost}, "username": {a.user}} {
		for _, name := range names {
			if len(name) > 255 {
				return fmt.Errorf("the %s %.20q… is longer than the 255 bytes AMQP allows", what, name)
			}
		}
	}
	return nil
}

// roots reads the CA certificates in a PEM file; no file means the
// machine's own.
func roots(file string) (*x509.CertPool, error) {
	if file == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(file) //nolint:gosec // the CA file the user named
	if err != nil {
		return nil, fmt.Errorf("RABBITMQ_CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("RABBITMQ_CA: %s holds no PEM certificate", file)
	}
	return pool, nil
}

// Name identifies the adapter.
func (*Adapter) Name() string { return "rabbitmq" }

// Open connects, declares evic's queue, binds it and starts consuming.
// It returns once the broker has confirmed the consumer, so a message
// published from then on is caught.
func (a *Adapter) Open(ctx context.Context) error {
	conn, err := a.dial(ctx)
	if err != nil {
		return err
	}
	a.conn, a.br = conn, bufio.NewReader(conn)
	a.msgs, a.done = make(chan broker.Message, queued), make(chan struct{})
	// Ctrl-C while connecting closes the connection under whatever is
	// blocked on it.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := a.greet(); err != nil {
		close(a.done)
		_ = conn.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	go a.read()
	go a.heartbeats()
	return nil
}

func (a *Adapter) dial(ctx context.Context) (net.Conn, error) {
	plain := &net.Dialer{Timeout: handshake}
	address := net.JoinHostPort(a.host, a.port)
	if !a.secure {
		return plain.DialContext(ctx, "tcp", address)
	}
	secured := tls.Dialer{NetDialer: plain, Config: &tls.Config{ServerName: a.host, RootCAs: a.roots, MinVersion: tls.VersionTLS12}}
	conn, err := secured.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("TLS: %w", err)
	}
	return conn, nil
}

// greet takes the connection from the first byte to a consumer on
// evic's queue.
func (a *Adapter) greet() error {
	_ = a.conn.SetDeadline(time.Now().Add(handshake))
	a.frames = firstFrames
	if err := a.login(); err != nil {
		return err
	}
	if err := a.send(channel, call(channelOpen).shortstr("")); err != nil {
		return err
	}
	if _, err := a.expect(channelOpenOK); err != nil {
		return err
	}
	// passive, durable, exclusive, auto-delete, no-wait: the third and
	// fourth, on a queue the broker names.
	if err := a.send(channel, call(queueDeclare).short(0).shortstr("").octet(0b01100).table()); err != nil {
		return err
	}
	r, err := a.expect(queueDeclareOK)
	if err != nil {
		return err
	}
	queue := r.shortstr()
	for _, exchange := range a.exchanges {
		for _, key := range a.keys {
			if err := a.send(channel, call(queueBind).short(0).shortstr(queue).shortstr(exchange).shortstr(key).octet(0).table()); err != nil {
				return err
			}
			if _, err := a.expect(queueBindOK); err != nil {
				return err
			}
		}
	}
	// no-local, no-ack, exclusive, no-wait: the second. evic only
	// watches, so there is nothing for it to acknowledge.
	if err := a.send(channel, call(basicConsume).short(0).shortstr(queue).shortstr("").octet(0b0010).table()); err != nil {
		return err
	}
	if _, err := a.expect(basicConsumeOK); err != nil {
		return err
	}
	return a.conn.SetDeadline(time.Time{})
}

// login is the connection's own handshake: who evic is, what the two
// sides agree about frames and heartbeats, and the virtual host.
// Caution implements broker.Cautioner. The broker's own guest account
// is no secret; a password the user gave is.
func (a *Adapter) Caution() string {
	if a.secure || a.pass == "" || (a.user == "guest" && a.pass == "guest") || !broker.Exposed(a.host) {
		return ""
	}
	return broker.PlaintextCaution("the RabbitMQ password", "amqps://")
}

func (a *Adapter) login() error {
	if _, err := a.conn.Write([]byte(greeting)); err != nil {
		return err
	}
	r, err := a.expect(connectionStart)
	if err != nil {
		return err
	}
	r.skip(2) // the protocol version, which the greeting settled
	r.table()
	if mechanisms := r.longstr(); !slices.Contains(strings.Fields(mechanisms), "PLAIN") {
		return fmt.Errorf("the broker does not take a username and password (it offers %s)", mechanisms)
	}
	// authentication_failure_close has the broker say why it refuses a
	// login in place of hanging up; consumer_cancel_notify has it say
	// when evic's queue goes.
	properties := []field{
		{"product", "evic"}, {"version", a.version}, {"platform", "Go"},
		{"capabilities", []field{{"authentication_failure_close", true}, {"consumer_cancel_notify", true}}},
	}
	if err := a.send(0, call(connectionStartOK).table(properties...).shortstr("PLAIN").longstr("\x00"+a.user+"\x00"+a.pass).shortstr("en_US")); err != nil {
		return err
	}
	if r, err = a.expect(connectionTune); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("the broker hung up when evic logged in: check the username and password")
		}
		return err
	}
	channels, frames, beat := r.short(), r.long(), r.short()
	// The broker proposes and a client may only go lower: evic never
	// takes more than it would have asked for, whatever is proposed.
	if frames == 0 || frames > defaultFrames {
		frames = defaultFrames
	}
	if beat == 0 || beat > heartbeat {
		beat = heartbeat
	}
	a.frames, a.beat = frames, time.Duration(beat)*time.Second
	if err := a.send(0, call(connectionTuneOK).short(channels).long(frames).short(beat)); err != nil {
		return err
	}
	if err := a.send(0, call(connectionOpen).shortstr(a.vhost).shortstr("").octet(0)); err != nil {
		return err
	}
	_, err = a.expect(connectionOpenOK)
	return err
}

// send writes one method frame.
func (a *Adapter) send(on uint16, w *writer) error {
	return a.write(frame{kind: frameMethod, channel: on, payload: w.b})
}

func (a *Adapter) write(f frame) error {
	a.writing.Lock()
	defer a.writing.Unlock()
	_ = a.conn.SetWriteDeadline(time.Now().Add(handshake))
	_, err := a.conn.Write(f.encode())
	return err
}

// expect reads the answer to a method evic sent while connecting. The
// broker says no by closing the channel or the connection, with its
// reason.
func (a *Adapter) expect(want method) (*reader, error) {
	for {
		f, err := readFrame(a.br, a.frames)
		if err != nil {
			return nil, fmt.Errorf("reading the broker's answer: %w", err)
		}
		if f.kind != frameMethod {
			continue
		}
		r := &reader{b: f.payload}
		switch got := r.method(); got {
		case want:
			return r, nil
		case connectionClose, channelClose:
			return nil, fmt.Errorf("the broker refused: %s", reason(r))
		default:
			return nil, fmt.Errorf("the broker answered with a method evic did not ask for (%d.%d)", got>>16, got&0xffff)
		}
	}
}

// reason reads why the broker closed a channel or the connection: a
// code and the broker's own words, which name what is wrong.
func reason(r *reader) string {
	code, text := r.short(), r.shortstr()
	if r.err != nil || text == "" {
		return fmt.Sprintf("code %d", code)
	}
	return text
}

// read takes what the broker sends until the connection ends.
func (a *Adapter) read() {
	defer close(a.done)
	for {
		f, err := a.next()
		if err != nil {
			a.err = fmt.Errorf("the connection to the broker ended: %w", err)
			return
		}
		if f.kind != frameMethod {
			continue
		}
		r := &reader{b: f.payload}
		switch r.method() {
		case basicDeliver:
			m, err := a.deliver(r)
			if err != nil {
				a.err = err
				return
			}
			a.msgs <- m
		case connectionClose, channelClose:
			a.err = fmt.Errorf("the broker closed the connection: %s", reason(r))
			return
		case connectionCloseOK:
			a.err = errors.New("the connection is closed")
			return
		case basicCancel:
			a.err = errors.New("the broker cancelled evic's consumer: its queue is gone")
			return
		}
	}
}

// next reads a frame. A broker that has nothing to say sends
// heartbeats, so twice the interval without a frame is a dead
// connection.
func (a *Adapter) next() (frame, error) {
	if a.beat > 0 {
		_ = a.conn.SetReadDeadline(time.Now().Add(2*a.beat + time.Second))
	}
	return readFrame(a.br, a.frames)
}

// deliver reads the rest of a message: after the method that announces
// it come a header frame with its size and properties, and as many body
// frames as the size needs.
func (a *Adapter) deliver(r *reader) (broker.Message, error) {
	r.shortstr() // the consumer's tag
	r.skip(9)    // the delivery tag, and whether it was redelivered
	exchange, key := r.shortstr(), r.shortstr()
	if r.err != nil {
		return broker.Message{}, r.err
	}
	f, err := a.next()
	if err != nil || f.kind != frameHeader {
		return broker.Message{}, errors.New("a message arrived without its header")
	}
	m := broker.Message{Received: time.Now()}
	var size int
	if m.Attributes, size, err = properties(&reader{b: f.payload}); err != nil {
		return broker.Message{}, err
	}
	for len(m.Body) < size {
		f, err := a.next()
		if err != nil || f.kind != frameBody || len(m.Body)+len(f.payload) > size {
			return broker.Message{}, errors.New("a message's body is not the size its header gives")
		}
		m.Body = append(m.Body, f.payload...)
	}
	// Where it was published is its routing key; a fanout exchange is
	// often published to without one, and then it is the exchange.
	m.Attributes[broker.AttrSubject] = key
	if key == "" {
		m.Attributes[broker.AttrSubject] = exchange
	}
	return m, nil
}

// properties reads a content header: how long the body is, and of the
// message's properties its headers, lower-cased, and its content type.
func properties(h *reader) (map[string]string, int, error) {
	h.skip(4) // the class and a weight nothing uses
	size, flags := h.longlong(), h.short()
	attrs := map[string]string{}
	var contentType string
	if flags&0x8000 != 0 {
		contentType = h.shortstr()
	}
	if flags&0x4000 != 0 {
		h.shortstr() // the content encoding
	}
	if flags&0x2000 != 0 {
		for name, value := range h.table() {
			if name = strings.ToLower(name); attrs[name] == "" {
				attrs[name] = value
			}
		}
	}
	if contentType != "" && attrs["content-type"] == "" {
		attrs["content-type"] = contentType
	}
	switch {
	case h.err != nil:
		return nil, 0, h.err
	case size > largest:
		return nil, 0, fmt.Errorf("a message of %d bytes is larger than RabbitMQ allows", size)
	}
	return attrs, int(size), nil //nolint:gosec // no larger than largest, checked just above
}

// heartbeats keeps the broker hearing from evic, which otherwise only
// listens: it sends one every half interval until the reader stops.
func (a *Adapter) heartbeats() {
	if a.beat == 0 {
		return
	}
	tick := time.NewTicker(a.beat / 2)
	defer tick.Stop()
	for {
		select {
		case <-a.done:
			return
		case <-tick.C:
			if a.write(frame{kind: frameHeartbeat}) != nil {
				return
			}
		}
	}
}

// Receive blocks until messages arrive or ctx ends. The connection
// ending is fatal to this adapter: its queue went with the connection
// and what was published meanwhile with it, so with --reconnect another
// is opened and the gap recorded.
func (a *Adapter) Receive(ctx context.Context) ([]broker.Message, error) {
	var first broker.Message
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case first = <-a.msgs:
	case <-a.done:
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

// Close tells the broker evic is going, waits a moment for it to agree
// and ends the connection; the broker deletes evic's queue with it. It
// is idempotent, and safe before Open.
func (a *Adapter) Close(ctx context.Context) error {
	if a.conn == nil {
		return nil
	}
	a.closing.Do(func() {
		_ = a.send(0, call(connectionClose).short(200).shortstr("evic is done").short(0).short(0))
		polite, cancel := context.WithTimeout(ctx, goodbye)
		defer cancel()
		_ = a.drain(polite)
		_ = a.conn.Close()
	})
	return a.drain(ctx)
}

// drain waits for the reader to stop, letting one blocked on a full
// queue see the end.
func (a *Adapter) drain(ctx context.Context) error {
	for {
		select {
		case <-a.done:
			return nil
		case <-a.msgs:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
