// Package rabbitmqtest is a RabbitMQ broker small enough to read, for
// tests: it logs a client in, declares its queue, keeps its bindings
// and delivers what the test publishes to the queues bound for it. It
// speaks only as much of AMQP 0-9-1 as evic uses.
package rabbitmqtest

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
)

const greeting = "AMQP\x00\x00\x09\x01"

// Config is how a Server behaves.
type Config struct {
	// User and Password are what a client must send; both empty admits
	// anyone.
	User, Password string
	// VHost is the one virtual host there is; empty admits any.
	VHost string
	// Exchanges are the exchanges that exist.
	Exchanges []string
	// Chunk is the most of a body sent in one frame; 0 sends it whole.
	Chunk int
	// Heartbeat is the interval the broker proposes, in seconds.
	Heartbeat uint16
}

// Server is a fake RabbitMQ broker on a local port.
type Server struct {
	Config
	ln    net.Listener
	mu    sync.Mutex
	conns map[net.Conn]*client
	beats int
}

// client is one connection: its bindings, and whether it consumes.
type client struct {
	bindings  []Binding
	consuming bool
}

// Binding is an exchange and the key a queue is bound to it with.
type Binding struct{ Exchange, Key string }

// Message is what a test publishes.
type Message struct {
	Exchange, Key string
	Body          string
	ContentType   string
	// Headers are sent as strings, but for Count, which is sent as a
	// 32-bit integer under the name "count" when it is not zero.
	Headers map[string]string
	Count   int32
}

// Start listens on a free local port.
func Start(c Config) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{Config: c, ln: ln, conns: map[net.Conn]*client{}}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s, nil
}

// Addr is the server's host:port.
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Close stops the server and drops every client.
func (s *Server) Close() {
	_ = s.ln.Close()
	s.Drop()
}

// Drop ends every connection, as a broker going away does.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn := range s.conns {
		_ = conn.Close()
	}
}

// Bindings are every consuming client's bindings, sorted.
func (s *Server) Bindings() []Binding {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Binding
	for _, c := range s.conns {
		if c.consuming {
			out = append(out, c.bindings...)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Exchange+" "+out[i].Key < out[j].Exchange+" "+out[j].Key })
	return out
}

// Heartbeats is how many heartbeat frames clients have sent.
func (s *Server) Heartbeats() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.beats
}

// Publish delivers a message to every consumer with a binding that
// matches it, once each, and reports how many that was.
func (s *Server) Publish(m Message) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	sent := 0
	for conn, c := range s.conns {
		if !c.consuming || !c.wants(m) {
			continue
		}
		for _, f := range s.delivery(m) {
			_, _ = conn.Write(f)
		}
		sent++
	}
	return sent
}

// Cancel tells every consumer its queue is gone.
func (s *Server) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn, c := range s.conns {
		if c.consuming {
			_, _ = conn.Write(method(1, 60, 30, shortstr("ctag-1"), []byte{0}))
		}
	}
}

func (c *client) wants(m Message) bool {
	for _, b := range c.bindings {
		if b.Exchange == m.Exchange && matches(strings.Split(b.Key, "."), strings.Split(m.Key, ".")) {
			return true
		}
	}
	return false
}

// matches is a topic exchange's rule: * is one word, # any number.
func matches(pattern, key []string) bool {
	switch {
	case len(pattern) == 0:
		return len(key) == 0
	case pattern[0] == "#":
		for i := 0; i <= len(key); i++ {
			if matches(pattern[1:], key[i:]) {
				return true
			}
		}
		return false
	case len(key) == 0:
		return false
	}
	return (pattern[0] == "*" || pattern[0] == key[0]) && matches(pattern[1:], key[1:])
}

// delivery is a message as frames: the method, the header and the body.
func (s *Server) delivery(m Message) [][]byte {
	deliver := method(1, 60, 60, shortstr("ctag-1"), u64(1), []byte{0}, shortstr(m.Exchange), shortstr(m.Key))
	var flags uint16
	var properties []byte
	if m.ContentType != "" {
		flags |= 0x8000
		properties = append(properties, shortstr(m.ContentType)...)
	}
	if len(m.Headers) > 0 || m.Count != 0 {
		flags |= 0x2000
		var table []byte
		for name, value := range m.Headers {
			table = append(append(append(table, shortstr(name)...), 'S'), longstr(value)...)
		}
		if m.Count != 0 {
			table = append(append(append(table, shortstr("count")...), 'I'), u32(uint32(m.Count))...) //nolint:gosec // the bits of a test's integer
		}
		properties = append(properties, longstr(string(table))...)
	}
	header := join(u16(60), u16(0), u64(uint64(len(m.Body))), u16(flags), properties)
	frames := [][]byte{deliver, frame(2, 1, header)}
	chunk := s.Chunk
	if chunk <= 0 {
		chunk = len(m.Body)
	}
	for body := m.Body; len(body) > 0; {
		n := min(chunk, len(body))
		frames = append(frames, frame(3, 1, []byte(body[:n])))
		body = body[n:]
	}
	return frames
}

func (s *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	br := bufio.NewReader(conn)
	hello := make([]byte, len(greeting))
	if _, err := io.ReadFull(br, hello); err != nil || string(hello) != greeting {
		_, _ = conn.Write([]byte(greeting))
		return
	}
	c := &client{}
	if !s.login(conn, br) {
		return
	}
	s.mu.Lock()
	s.conns[conn] = c
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()
	for {
		kind, payload, err := read(br)
		if err != nil {
			return
		}
		if kind == 8 {
			s.mu.Lock()
			s.beats++
			s.mu.Unlock()
			continue
		}
		if !s.answer(conn, c, payload) {
			return
		}
	}
}

// login is the connection's handshake; it reports whether the client
// got in.
func (s *Server) login(conn net.Conn, br *bufio.Reader) bool {
	_, _ = conn.Write(method(0, 10, 10, []byte{0, 9}, longstr(""), longstr("PLAIN AMQPLAIN"), longstr("en_US")))
	_, payload, err := read(br)
	if err != nil {
		return false
	}
	in := &args{b: payload[4:]}
	in.longstr() // the client's properties
	in.shortstr()
	response := in.longstr()
	if (s.User != "" || s.Password != "") && response != "\x00"+s.User+"\x00"+s.Password {
		_, _ = conn.Write(closing(0, 10, 403, "ACCESS_REFUSED - Login was refused using authentication mechanism PLAIN."))
		return false
	}
	_, _ = conn.Write(method(0, 10, 30, u16(2047), u32(131072), u16(s.Heartbeat)))
	if _, _, err := read(br); err != nil { // tune-ok
		return false
	}
	_, payload, err = read(br)
	if err != nil {
		return false
	}
	in = &args{b: payload[4:]}
	if vhost := in.shortstr(); s.VHost != "" && vhost != s.VHost {
		_, _ = conn.Write(closing(0, 10, 530, fmt.Sprintf("NOT_ALLOWED - vhost %s not found", vhost)))
		return false
	}
	_, _ = conn.Write(method(0, 10, 41, shortstr("")))
	return true
}

// answer replies to one method; false ends the connection.
func (s *Server) answer(conn net.Conn, c *client, payload []byte) bool {
	in := &args{b: payload[4:]}
	var reply []byte
	switch class, number := binary.BigEndian.Uint16(payload), binary.BigEndian.Uint16(payload[2:]); class<<8 | number {
	case 20<<8 | 10:
		reply = method(1, 20, 11, longstr(""))
	case 50<<8 | 10:
		reply = method(1, 50, 11, shortstr("amq.gen-evic"), u32(0), u32(0))
	case 50<<8 | 20:
		in.take(2)
		in.shortstr()
		b := Binding{Exchange: in.shortstr(), Key: in.shortstr()}
		if !s.has(b.Exchange) {
			_, _ = conn.Write(closing(1, 20, 404, fmt.Sprintf("NOT_FOUND - no exchange '%s' in vhost '/'", b.Exchange)))
			return true
		}
		s.mu.Lock()
		c.bindings = append(c.bindings, b)
		s.mu.Unlock()
		reply = method(1, 50, 21)
	case 60<<8 | 20:
		// Consuming and the answer go out under one lock, so a message
		// published the moment the client hears it is delivered after.
		s.mu.Lock()
		c.consuming = true
		_, _ = conn.Write(method(1, 60, 21, shortstr("ctag-1")))
		s.mu.Unlock()
		return true
	case 10<<8 | 50:
		_, _ = conn.Write(method(0, 10, 51))
		return false
	default:
		return false
	}
	_, _ = conn.Write(reply)
	return true
}

func (s *Server) has(exchange string) bool {
	for _, e := range s.Exchanges {
		if e == exchange {
			return true
		}
	}
	return false
}

// read takes one frame: its kind and its payload.
func read(br *bufio.Reader) (byte, []byte, error) {
	var head [7]byte
	if _, err := io.ReadFull(br, head[:]); err != nil {
		return 0, nil, err
	}
	body := make([]byte, binary.BigEndian.Uint32(head[3:])+1)
	if _, err := io.ReadFull(br, body); err != nil {
		return 0, nil, err
	}
	return head[0], body[:len(body)-1], nil
}

// args reads the strings in a method's arguments.
type args struct{ b []byte }

func (a *args) take(n int) []byte {
	if n > len(a.b) {
		n = len(a.b)
	}
	out := a.b[:n]
	a.b = a.b[n:]
	return out
}

func (a *args) shortstr() string {
	n := a.take(1)
	if len(n) == 0 {
		return ""
	}
	return string(a.take(int(n[0])))
}

func (a *args) longstr() string {
	n := a.take(4)
	if len(n) < 4 {
		return ""
	}
	return string(a.take(int(binary.BigEndian.Uint32(n))))
}

func u16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

func shortstr(s string) []byte { return append([]byte{byte(len(s))}, s...) } //nolint:gosec // a test's short names
func longstr(s string) []byte  { return append(u32(uint32(len(s))), s...) }  //nolint:gosec // a test's strings
func join(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// frame lays a payload out as a frame.
func frame(kind byte, channel uint16, payload []byte) []byte {
	return join([]byte{kind}, u16(channel), u32(uint32(len(payload))), payload, []byte{0xCE}) //nolint:gosec // a test's frames are small
}

// method is a method frame: its class, its number and its arguments.
func method(channel, class, number uint16, arguments ...[]byte) []byte {
	return frame(1, channel, join(append([][]byte{u16(class), u16(number)}, arguments...)...))
}

// closing is connection.close or channel.close with a reason.
func closing(channel, class uint16, code uint16, text string) []byte {
	return method(channel, class, map[uint16]uint16{10: 50, 20: 40}[class], u16(code), shortstr(text), u16(0), u16(0))
}
