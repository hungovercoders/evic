// Package kafkatest is a Kafka cluster small enough for a test: it
// answers the requests evic makes, at the versions it makes them, and
// holds its topics in memory.
package kafkatest

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config is the cluster to start.
type Config struct {
	// Topics are the topics and how many partitions each has.
	Topics map[string]int
	// Brokers is how many brokers lead the partitions; none means one.
	Brokers int
	// User and Password, when set, must be presented, with Mechanism:
	// PLAIN (the default) or SCRAM-SHA-256.
	User, Password, Mechanism string
	// Compression is how batches are sent: none, gzip, snappy or lz4.
	Compression string
}

// Header is one header of a record.
type Header struct{ Name, Value string }

type record struct {
	value   []byte
	headers []Header
}

// Cluster is a running fake.
type Cluster struct {
	cfg       Config
	listeners []net.Listener

	mu      sync.Mutex
	logs    map[string][][]record
	moved   map[string]bool
	conns   []net.Conn
	changed chan struct{}
	closed  bool
}

// Start listens on free local ports, one for each broker.
func Start(cfg Config) (*Cluster, error) {
	if cfg.Brokers < 1 {
		cfg.Brokers = 1
	}
	c := &Cluster{cfg: cfg, logs: map[string][][]record{}, moved: map[string]bool{}, changed: make(chan struct{})}
	for topic, n := range cfg.Topics {
		c.logs[topic] = make([][]record, n)
	}
	for range cfg.Brokers {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			c.Close()
			return nil, err
		}
		c.listeners = append(c.listeners, ln)
	}
	for id, ln := range c.listeners {
		go c.accept(int32(id), ln) //nolint:gosec // a handful of brokers
	}
	return c, nil
}

// Addr is the first broker's address.
func (c *Cluster) Addr() string { return c.listeners[0].Addr().String() }

// Publish appends a record to a partition of a topic.
func (c *Cluster) Publish(topic string, partition int, value string, headers ...Header) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.logs[topic][partition] = append(c.logs[topic][partition], record{[]byte(value), headers})
	c.wake()
}

// Move makes the topic's leaders answer that they no longer lead it,
// and the cluster that it has no leader yet, until Settle.
func (c *Cluster) Move(topic string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.moved[topic] = true
	c.wake()
}

// Settle ends a move: the topic's leaders lead it again.
func (c *Cluster) Settle(topic string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.moved, topic)
	c.wake()
}

// Drop ends every connection, as a broker going away would.
func (c *Cluster) Drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conn := range c.conns {
		_ = conn.Close()
	}
}

// Close stops the cluster.
func (c *Cluster) Close() {
	c.mu.Lock()
	c.closed = true
	c.wake()
	c.mu.Unlock()
	for _, ln := range c.listeners {
		_ = ln.Close()
	}
	c.Drop()
}

// wake lets every waiting fetch look again. The caller holds mu.
func (c *Cluster) wake() {
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *Cluster) leader(partition int32) int32 {
	return partition % int32(len(c.listeners)) //nolint:gosec // a handful of brokers
}

func (c *Cluster) accept(id int32, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		c.mu.Lock()
		c.conns = append(c.conns, conn)
		c.mu.Unlock()
		go c.serve(id, conn)
	}
}

// session is one connection's progress through logging in.
type session struct {
	broker  int32
	allowed bool
	scram   *scram
}

func (c *Cluster) serve(id int32, conn net.Conn) {
	defer func() { _ = conn.Close() }()
	s := &session{broker: id, allowed: c.cfg.User == ""}
	for {
		var head [4]byte
		if _, err := io.ReadFull(conn, head[:]); err != nil {
			return
		}
		raw := make([]byte, binary.BigEndian.Uint32(head[:]))
		if _, err := io.ReadFull(conn, raw); err != nil {
			return
		}
		in := &reader{b: raw}
		api := in.int16()
		in.int16() // the version: evic's are the ones spoken here
		corr := in.int32()
		in.str() // the client's ID
		out := &writer{}
		out.int32(0)
		out.int32(corr)
		if !c.answer(s, api, in, out) {
			return
		}
		binary.BigEndian.PutUint32(out.b, uint32(len(out.b)-4)) //nolint:gosec // a test's worth of bytes
		if _, err := conn.Write(out.b); err != nil {
			return
		}
	}
}

// answer writes the response to one request; false hangs up instead,
// as a broker does on a client that has not logged in.
func (c *Cluster) answer(s *session, api int16, in *reader, out *writer) bool {
	switch api {
	case 18:
		out.int16(0)
		out.int32(5)
		for _, offered := range [][3]int16{{1, 4, 17}, {2, 1, 10}, {3, 4, 13}, {17, 0, 1}, {36, 0, 2}} {
			out.int16(offered[0])
			out.int16(offered[1])
			out.int16(offered[2])
		}
		return true
	case 17:
		c.handshake(in, out)
		return true
	case 36:
		c.authenticate(s, in, out)
		return true
	}
	if !s.allowed {
		return false
	}
	switch api {
	case 3:
		c.metadata(in, out)
	case 2:
		c.listOffsets(in, out)
	case 1:
		c.fetch(s, in, out)
	default:
		return false
	}
	return true
}

func (c *Cluster) mechanism() string {
	if c.cfg.Mechanism == "" {
		return "PLAIN"
	}
	return c.cfg.Mechanism
}

func (c *Cluster) handshake(in *reader, out *writer) {
	if in.str() == c.mechanism() && c.cfg.User != "" {
		out.int16(0)
	} else {
		out.int16(33)
	}
	out.int32(1)
	out.str(c.mechanism())
}

func (c *Cluster) authenticate(s *session, in *reader, out *writer) {
	step := in.bytes()
	var answer []byte
	ok := false
	if c.mechanism() == "PLAIN" {
		ok = string(step) == "\x00"+c.cfg.User+"\x00"+c.cfg.Password
		s.allowed = ok
	} else {
		if s.scram == nil {
			s.scram = &scram{user: c.cfg.User, pass: c.cfg.Password}
			answer, ok = s.scram.first(string(step))
		} else {
			answer, ok = s.scram.final(string(step))
			s.allowed = ok
		}
	}
	if !ok {
		out.int16(58)
		out.str("Authentication failed")
		out.bytes(nil)
		return
	}
	out.int16(0)
	out.int16(-1)
	out.bytes(answer)
}

// scram is the server's side of SCRAM-SHA-256.
type scram struct {
	user, pass   string
	bare, first_ string
	nonce        string
}

var salt = []byte("evic-test-salt")

func (s *scram) first(msg string) ([]byte, bool) {
	bare, ok := strings.CutPrefix(msg, "n,,")
	if !ok || !strings.HasPrefix(bare, "n="+s.user+",r=") {
		return nil, false
	}
	s.bare = bare
	s.nonce = strings.TrimPrefix(bare, "n="+s.user+",r=") + "server"
	s.first_ = "r=" + s.nonce + ",s=" + base64.StdEncoding.EncodeToString(salt) + ",i=4096"
	return []byte(s.first_), true
}

func (s *scram) final(msg string) ([]byte, bool) {
	unproven, proof, ok := strings.Cut(msg, ",p=")
	if !ok || unproven != "c=biws,r="+s.nonce {
		return nil, false
	}
	salted, _ := pbkdf2.Key(sha256.New, s.pass, salt, 4096, sha256.Size)
	message := []byte(s.bare + "," + s.first_ + "," + unproven)
	clientKey := mac(salted, []byte("Client Key"))
	stored := sha256.Sum256(clientKey)
	want := mac(stored[:], message)
	for i := range want {
		want[i] ^= clientKey[i]
	}
	got, err := base64.StdEncoding.DecodeString(proof)
	if err != nil || !hmac.Equal(got, want) {
		return nil, false
	}
	return []byte("v=" + base64.StdEncoding.EncodeToString(mac(mac(salted, []byte("Server Key")), message))), true
}

func mac(key, message []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(message)
	return m.Sum(nil)
}

func (c *Cluster) metadata(in *reader, out *writer) {
	var topics []string
	for n := in.int32(); n > 0; n-- {
		topics = append(topics, in.str())
	}
	out.int32(0)                       // throttling
	out.int32(int32(len(c.listeners))) //nolint:gosec // a handful of brokers
	for id, ln := range c.listeners {
		host, port, _ := net.SplitHostPort(ln.Addr().String())
		number, _ := strconv.ParseInt(port, 10, 32)
		out.int32(int32(id)) //nolint:gosec // a handful of brokers
		out.str(host)
		out.int32(int32(number)) //nolint:gosec // a port
		out.int16(-1)            // no rack
	}
	out.str("evic-test")
	out.int32(0)                  // the controller
	out.int32(int32(len(topics))) //nolint:gosec // a handful of topics
	for _, topic := range topics {
		n, ok := c.cfg.Topics[topic]
		if !ok {
			out.int16(3)
			out.str(topic)
			out.int8(0)
			out.int32(0)
			continue
		}
		out.int16(0)
		out.str(topic)
		out.int8(0)
		out.int32(int32(n)) //nolint:gosec // a handful of partitions
		c.mu.Lock()
		moved := c.moved[topic]
		c.mu.Unlock()
		for p := range int32(n) { //nolint:gosec // a handful of partitions
			leader := c.leader(p)
			if moved { // mid-election: the partition has no leader to name
				out.int16(5)
				leader = -1
			} else {
				out.int16(0)
			}
			out.int32(p)
			out.int32(leader)
			for range 2 { // the replicas, and those in sync
				out.int32(1)
				out.int32(c.leader(p))
			}
		}
	}
}

// asked is one partition of a request.
type asked struct {
	topic     string
	partition int32
	offset    int64
}

// partitions reads the topics and partitions of a request, each
// followed by an int64 and by skip more bytes.
func partitions(in *reader, skip int) []asked {
	var out []asked
	for n := in.int32(); n > 0; n-- {
		topic := in.str()
		for m := in.int32(); m > 0; m-- {
			out = append(out, asked{topic, in.int32(), in.int64()})
			in.take(skip)
		}
	}
	return out
}

// grouped writes one response entry for each partition asked about,
// topic by topic.
func grouped(out *writer, parts []asked, entry func(asked)) {
	byTopic := map[string][]asked{}
	for _, p := range parts {
		byTopic[p.topic] = append(byTopic[p.topic], p)
	}
	names := make([]string, 0, len(byTopic))
	for name := range byTopic {
		names = append(names, name)
	}
	sort.Strings(names)
	out.int32(int32(len(names))) //nolint:gosec // a handful of topics
	for _, name := range names {
		out.str(name)
		out.int32(int32(len(byTopic[name]))) //nolint:gosec // a handful of partitions
		for _, p := range byTopic[name] {
			entry(p)
		}
	}
}

func (c *Cluster) listOffsets(in *reader, out *writer) {
	in.int32() // the replica
	parts := partitions(in, 0)
	c.mu.Lock()
	defer c.mu.Unlock()
	grouped(out, parts, func(p asked) {
		out.int32(p.partition)
		out.int16(0)
		out.int64(-1)
		out.int64(int64(len(c.logs[p.topic][p.partition])))
	})
}

func (c *Cluster) fetch(s *session, in *reader, out *writer) {
	in.int32() // the replica
	wait := time.Duration(in.int32()) * time.Millisecond
	in.take(9) // the least and most bytes, and the isolation level
	parts := partitions(in, 4)
	deadline := time.After(wait)
	for {
		c.mu.Lock()
		ready := c.closed
		for _, p := range parts {
			ready = ready || c.moved[p.topic] || int64(len(c.logs[p.topic][p.partition])) > p.offset
		}
		changed := c.changed
		if ready {
			break
		}
		c.mu.Unlock()
		select {
		case <-changed:
			continue
		case <-deadline:
		}
		c.mu.Lock()
		break
	}
	defer c.mu.Unlock()
	out.int32(0) // throttling
	grouped(out, parts, func(p asked) {
		log := c.logs[p.topic][p.partition]
		out.int32(p.partition)
		if c.moved[p.topic] || c.leader(p.partition) != s.broker {
			out.int16(6)
		} else {
			out.int16(0)
		}
		out.int64(int64(len(log)))
		out.int64(int64(len(log)))
		out.int32(-1) // no aborted transactions
		if c.moved[p.topic] || p.offset >= int64(len(log)) {
			out.bytes(nil)
			return
		}
		// A batch starts where the log does, as a real one may start
		// before the offset asked for.
		out.bytes(c.batch(0, log))
	})
}

// batch encodes records as one record batch.
func (c *Cluster) batch(base int64, records []record) []byte {
	body := &writer{}
	for i, rec := range records {
		r := &writer{}
		r.int8(0)
		r.varint(0)
		r.varint(int64(i))
		r.varint(-1) // no key
		r.varint(int64(len(rec.value)))
		r.b = append(r.b, rec.value...)
		r.varint(int64(len(rec.headers)))
		for _, h := range rec.headers {
			r.varint(int64(len(h.Name)))
			r.b = append(r.b, h.Name...)
			r.varint(int64(len(h.Value)))
			r.b = append(r.b, h.Value...)
		}
		body.varint(int64(len(r.b)))
		body.b = append(body.b, r.b...)
	}
	codec, packed := c.compress(body.b)
	rest := &writer{} // what the checksum covers
	rest.int16(codec)
	rest.int32(int32(len(records) - 1)) //nolint:gosec // a test's worth of records
	rest.int64(0)
	rest.int64(0)
	rest.int64(-1) // no producer
	rest.int16(-1)
	rest.int32(-1)
	rest.int32(int32(len(records))) //nolint:gosec // a test's worth of records
	rest.b = append(rest.b, packed...)
	out := &writer{}
	out.int64(base)
	out.int32(int32(9 + len(rest.b)))                                           //nolint:gosec // a test's worth of bytes
	out.int32(0)                                                                // the leader's epoch
	out.int8(2)                                                                 // the format
	out.int32(int32(crc32.Checksum(rest.b, crc32.MakeTable(crc32.Castagnoli)))) //nolint:gosec // a checksum's bits
	out.b = append(out.b, rest.b...)
	return out.b
}

// compress packs a batch's records the way the cluster is set to. The
// snappy and lz4 it writes hold no matches, only literals: enough for
// the framing, and the decoders have tests of their own for the rest.
func (c *Cluster) compress(raw []byte) (int16, []byte) {
	switch c.cfg.Compression {
	case "gzip":
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(raw)
		_ = zw.Close()
		return 1, buf.Bytes()
	case "snappy":
		block := binary.AppendUvarint(nil, uint64(len(raw)))
		for len(raw) > 0 {
			n := min(len(raw), 60)
			block = append(block, byte(n-1)<<2) //nolint:gosec // at most 59
			block = append(block, raw[:n]...)
			raw = raw[n:]
		}
		out := []byte{0x82, 'S', 'N', 'A', 'P', 'P', 'Y', 0, 0, 0, 0, 1, 0, 0, 0, 1}
		out = binary.BigEndian.AppendUint32(out, uint32(len(block))) //nolint:gosec // a test's worth of bytes
		return 2, append(out, block...)
	case "lz4":
		out := []byte{0x04, 0x22, 0x4d, 0x18, 0x60, 0x40, 0x82}
		out = binary.LittleEndian.AppendUint32(out, uint32(len(raw))|0x80000000) //nolint:gosec // a test's worth of bytes
		out = append(out, raw...)
		return 3, append(out, 0, 0, 0, 0)
	}
	return 0, raw
}

type writer struct{ b []byte }

func (w *writer) int8(v byte)   { w.b = append(w.b, v) }
func (w *writer) int16(v int16) { w.b = binary.BigEndian.AppendUint16(w.b, uint16(v)) } //nolint:gosec // the wire's two's complement
func (w *writer) int32(v int32) { w.b = binary.BigEndian.AppendUint32(w.b, uint32(v)) } //nolint:gosec // the wire's two's complement
func (w *writer) int64(v int64) { w.b = binary.BigEndian.AppendUint64(w.b, uint64(v)) } //nolint:gosec // the wire's two's complement
func (w *writer) varint(v int64) {
	w.b = binary.AppendVarint(w.b, v)
}

func (w *writer) str(s string) {
	w.int16(int16(len(s))) //nolint:gosec // short names
	w.b = append(w.b, s...)
}

func (w *writer) bytes(b []byte) {
	if b == nil {
		w.int32(-1)
		return
	}
	w.int32(int32(len(b))) //nolint:gosec // a test's worth of bytes
	w.b = append(w.b, b...)
}

// reader reads a request evic wrote; one cut short reads as zeros.
type reader struct{ b []byte }

func (r *reader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.b = nil
		return make([]byte, max(n, 0))
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) int16() int16 { return int16(binary.BigEndian.Uint16(r.take(2))) } //nolint:gosec // the wire's two's complement
func (r *reader) int32() int32 { return int32(binary.BigEndian.Uint32(r.take(4))) } //nolint:gosec // the wire's two's complement
func (r *reader) int64() int64 { return int64(binary.BigEndian.Uint64(r.take(8))) } //nolint:gosec // the wire's two's complement

func (r *reader) str() string {
	n := r.int16()
	if n < 0 {
		return ""
	}
	return string(r.take(int(n)))
}

func (r *reader) bytes() []byte {
	n := r.int32()
	if n < 0 {
		return nil
	}
	return r.take(int(n))
}
