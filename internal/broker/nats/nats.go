// Package nats is the NATS adapter: a plain subscriber on one or more
// subjects, over a client for the NATS protocol written from its
// documentation. Nothing is created on the server, so there is nothing
// to remove: the subscriptions end with the connection.
package nats

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

const (
	defaultPort = "4222"
	// handshake bounds each step of connecting: the dial, the server's
	// greeting, TLS, and the wait for the subscriptions to be live.
	handshake = 10 * time.Second
	// queued is how many messages wait for Receive before the reader
	// stops taking more from the server.
	queued = 1024
	// batch is the most Receive hands over at once.
	batch = 100
	// largestPayload is the most a NATS server can be configured to
	// carry in one message; a server that claims more is not believed.
	largestPayload = 64 << 20
)

// Options says where the server is and what to listen to.
type Options struct {
	// URL is nats://host[:port] or tls://host[:port], with an optional
	// user:password@ or token@ before the host. A bare host[:port] is
	// read as nats://.
	URL string
	// Subjects are what to subscribe to; none means everything (">").
	Subjects []string
	// Env reads the environment (NATS_USER, NATS_PASSWORD, NATS_TOKEN,
	// NATS_CA); nil is os.Getenv.
	Env func(string) string
	// Version is sent to the server as the client's version.
	Version string
}

// Adapter listens on a NATS server.
type Adapter struct {
	host, port        string
	secure            bool
	user, pass, token string
	roots             *x509.CertPool
	subjects          []string
	version           string

	conn    net.Conn
	writing sync.Mutex
	msgs    chan broker.Message
	ready   chan struct{} // closed when the subscriptions are live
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
		raw = "nats://" + raw
	}
	// A URL that does not parse is not echoed: it may hold a password.
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return nil, errors.New("not a NATS address: want nats://host:port or tls://host:port")
	}
	a := &Adapter{host: u.Hostname(), port: u.Port(), version: o.Version}
	switch u.Scheme {
	case "nats":
	case "tls":
		a.secure = true
	default:
		return nil, fmt.Errorf("the scheme %q is not one evic speaks: use nats:// or tls://", u.Scheme)
	}
	if a.port == "" {
		a.port = defaultPort
	}
	a.credentials(u.User, env)
	if a.roots, err = roots(env("NATS_CA")); err != nil {
		return nil, err
	}
	a.subjects = o.Subjects
	if len(a.subjects) == 0 {
		a.subjects = []string{">"}
	}
	for _, s := range a.subjects {
		if err := checkSubject(s); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// credentials takes who evic is from the address, or failing that from
// the environment: a user and password, or a token.
func (a *Adapter) credentials(in *url.Userinfo, env func(string) string) {
	if in == nil {
		a.user, a.pass, a.token = env("NATS_USER"), env("NATS_PASSWORD"), env("NATS_TOKEN")
		return
	}
	if pass, ok := in.Password(); ok {
		a.user, a.pass = in.Username(), pass
		return
	}
	a.token = in.Username()
}

// roots reads the CA certificates in a PEM file; no file means the
// machine's own.
func roots(file string) (*x509.CertPool, error) {
	if file == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(file) //nolint:gosec // the CA file the user named
	if err != nil {
		return nil, fmt.Errorf("NATS_CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("NATS_CA: %s holds no PEM certificate", file)
	}
	return pool, nil
}

// checkSubject holds a subject to NATS's rules: tokens separated by
// dots, * standing for one token and > for the rest.
func checkSubject(s string) error {
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return fmt.Errorf("the subject %q is empty or has white space in it", s)
	}
	tokens := strings.Split(s, ".")
	for i, t := range tokens {
		switch {
		case t == "":
			return fmt.Errorf("the subject %q has an empty token", s)
		case t == ">" && i != len(tokens)-1:
			return fmt.Errorf("the subject %q has > before its last token", s)
		case len(t) > 1 && strings.ContainsAny(t, "*>"):
			return fmt.Errorf("the subject %q has a wildcard inside a token: * and > stand alone", s)
		}
	}
	return nil
}

// Name identifies the adapter.
func (*Adapter) Name() string { return "nats" }

// Subjects are what the adapter subscribes to.
func (a *Adapter) Subjects() []string { return a.subjects }

// info is what the server says about itself when a client connects.
type info struct {
	TLSRequired  bool  `json:"tls_required"`
	TLSAvailable bool  `json:"tls_available"`
	Headers      bool  `json:"headers"`
	MaxPayload   int64 `json:"max_payload"`
}

// Open connects, subscribes and returns once the server has confirmed
// it: a PING sent after the subscriptions is answered only when they
// are in place, so a message published from then on is caught.
func (a *Adapter) Open(ctx context.Context) error {
	dialer := net.Dialer{Timeout: handshake}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(a.host, a.port))
	if err != nil {
		return err
	}
	a.conn = conn
	a.msgs = make(chan broker.Message, queued)
	a.ready, a.done = make(chan struct{}), make(chan struct{})
	// Ctrl-C while connecting closes the connection under whatever is
	// blocked on it.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	br, limit, err := a.greet()
	if err != nil {
		close(a.done)
		_ = a.conn.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	go a.read(br, limit)

	timer := time.NewTimer(handshake)
	defer timer.Stop()
	select {
	case <-a.ready:
		return nil
	case <-a.done:
		err = a.err
	case <-timer.C:
		err = errors.New("the server did not confirm the subscriptions in time")
	case <-ctx.Done():
		err = ctx.Err()
	}
	_ = a.Close(context.Background())
	return err
}

// greet reads the server's INFO, turns on TLS when either side wants it,
// and sends CONNECT, the subscriptions and the PING that confirms them.
func (a *Adapter) greet() (*bufio.Reader, int64, error) {
	_ = a.conn.SetDeadline(time.Now().Add(handshake))
	br := bufio.NewReader(a.conn)
	line, err := readLine(br)
	if err != nil {
		return nil, 0, fmt.Errorf("reading the server's greeting: %w", err)
	}
	op, rest, _ := strings.Cut(line, " ")
	var in info
	if !strings.EqualFold(op, "INFO") || json.Unmarshal([]byte(rest), &in) != nil {
		return nil, 0, errors.New("what answered is not a NATS server")
	}
	if a.secure || in.TLSRequired {
		if !in.TLSRequired && !in.TLSAvailable {
			return nil, 0, errors.New("tls:// was asked for, and the server does not offer TLS")
		}
		secured := tls.Client(a.conn, &tls.Config{ServerName: a.host, RootCAs: a.roots, MinVersion: tls.VersionTLS12})
		if err := secured.Handshake(); err != nil {
			return nil, 0, fmt.Errorf("TLS: %w", err)
		}
		a.conn = secured
		br = bufio.NewReader(a.conn)
	}
	connect, _ := json.Marshal(map[string]any{
		"verbose": false, "pedantic": false, "tls_required": a.secure || in.TLSRequired,
		"name": "evic", "lang": "go", "version": a.version, "protocol": 1,
		"headers": in.Headers, "echo": true,
		"user": a.user, "pass": a.pass, "auth_token": a.token,
	})
	var out strings.Builder
	fmt.Fprintf(&out, "CONNECT %s\r\n", connect)
	for i, s := range a.subjects {
		fmt.Fprintf(&out, "SUB %s %d\r\n", s, i+1)
	}
	out.WriteString("PING\r\n")
	if _, err := a.conn.Write([]byte(out.String())); err != nil {
		return nil, 0, err
	}
	_ = a.conn.SetDeadline(time.Time{})
	// The server says how large a payload may be, and is believed only
	// within the range a NATS server can be configured to.
	limit := min(max(in.MaxPayload, 1<<20), largestPayload)
	return br, 2 * limit, nil // headers travel on top of the payload
}

// read takes what the server sends until the connection ends.
func (a *Adapter) read(br *bufio.Reader, limit int64) {
	defer close(a.done)
	confirmed := false
	for {
		line, err := readLine(br)
		if err != nil {
			a.err = fmt.Errorf("the connection to the server ended: %w", err)
			return
		}
		op, rest, _ := strings.Cut(line, " ")
		switch strings.ToUpper(op) {
		case "MSG", "HMSG":
			m, err := readMessage(br, strings.ToUpper(op) == "HMSG", rest, limit)
			if err != nil {
				a.err = err
				return
			}
			a.msgs <- m
		case "PING":
			if err := a.write("PONG\r\n"); err != nil {
				a.err = err
				return
			}
		case "PONG":
			if !confirmed {
				confirmed = true
				close(a.ready)
			}
		case "-ERR":
			a.err = fmt.Errorf("the server refused: %s", strings.Trim(rest, "' "))
			return
		default: // +OK, and INFO when the cluster changes
		}
	}
}

// Caution implements broker.Cautioner. On nats:// the server decides
// whether the connection is encrypted, and says so before it is: the
// user's credentials follow whatever answer comes back.
func (a *Adapter) Caution() string {
	if a.secure || (a.user == "" && a.pass == "" && a.token == "") || !broker.Exposed(a.host) {
		return ""
	}
	return broker.PlaintextCaution("the NATS credentials", "tls://, which refuses a server that does not encrypt")
}

func (a *Adapter) write(s string) error {
	a.writing.Lock()
	defer a.writing.Unlock()
	_ = a.conn.SetWriteDeadline(time.Now().Add(handshake))
	_, err := a.conn.Write([]byte(s))
	return err
}

// readMessage reads the rest of a MSG or HMSG: the arguments on its
// line are the subject, the subscription, perhaps a reply subject, and
// the sizes; then the headers, if any, and the payload.
func readMessage(br *bufio.Reader, headers bool, args string, limit int64) (broker.Message, error) {
	f := strings.Fields(args)
	head, total, err := sizes(f, headers, limit)
	if err != nil {
		return broker.Message{}, fmt.Errorf("a message the server sent cannot be read (%q): %w", args, err)
	}
	raw := make([]byte, total+2) // and the CRLF that ends it
	if _, err := readFull(br, raw); err != nil {
		return broker.Message{}, fmt.Errorf("the connection to the server ended: %w", err)
	}
	m := broker.Message{Body: raw[head:total], Attributes: map[string]string{}, Received: time.Now()}
	// The first line of the headers is the version, NATS/1.0.
	for i, line := range strings.Split(string(raw[:head]), "\r\n") {
		name, value, ok := strings.Cut(line, ":")
		if i == 0 || !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if _, seen := m.Attributes[name]; !seen {
			m.Attributes[name] = strings.TrimSpace(value)
		}
	}
	m.Attributes[broker.AttrSubject] = f[0]
	return m, nil
}

// sizes reads the byte counts that end a message's line: the total, and
// before it, when there are headers, how much of the total they take.
func sizes(f []string, headers bool, limit int64) (head, total int64, err error) {
	counts := 1
	if headers {
		counts = 2
	}
	if len(f) < 2+counts || len(f) > 3+counts {
		return 0, 0, errors.New("it has the wrong number of arguments")
	}
	if _, err := fmt.Sscan(f[len(f)-1], &total); err != nil || total < 0 || total > limit {
		return 0, 0, errors.New("its size is not one evic will take")
	}
	if !headers {
		return 0, total, nil
	}
	if _, err := fmt.Sscan(f[len(f)-2], &head); err != nil || head < 0 || head > total {
		return 0, 0, errors.New("the size of its headers cannot be right")
	}
	return head, total, nil
}

func readFull(br *bufio.Reader, into []byte) (int, error) {
	n := 0
	for n < len(into) {
		got, err := br.Read(into[n:])
		n += got
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// readLine reads one protocol line without its CRLF. A line is a few
// hundred bytes but for INFO, which lists the cluster.
func readLine(br *bufio.Reader) (string, error) {
	var line []byte
	for {
		part, err := br.ReadSlice('\n')
		line = append(line, part...)
		if err == nil {
			return strings.TrimRight(string(line), "\r\n"), nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) || len(line) > 1<<20 {
			return "", err
		}
	}
}

// Receive blocks until messages arrive or ctx ends. The connection
// ending is fatal to this adapter: what was published while it was away
// is gone, so with --reconnect another is opened and the gap recorded.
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

// Close ends the connection, and with it the subscriptions. It is
// idempotent, and safe before Open.
func (a *Adapter) Close(ctx context.Context) error {
	if a.conn == nil {
		return nil
	}
	a.closing.Do(func() { _ = a.conn.Close() })
	for {
		select {
		case <-a.done:
			return nil
		case <-a.msgs: // let a reader blocked on a full queue see the end
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
