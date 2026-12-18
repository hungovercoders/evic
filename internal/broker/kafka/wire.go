// The wire: Kafka's framing and the primitive types its requests and
// responses are built from, in the versions from before flexible
// encoding, which every broker since 0.11 still speaks.

package kafka

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// The requests evic makes, each at the oldest version that carries what
// it needs: the record format of 0.11, and nothing a 4.x broker has
// dropped.
const (
	apiFetch       int16 = 1
	apiListOffsets int16 = 2
	apiMetadata    int16 = 3
	apiHandshake   int16 = 17
	apiVersions    int16 = 18
	apiAuthorise   int16 = 36
)

var versions = map[int16]int16{
	apiFetch:       4,
	apiListOffsets: 1,
	apiMetadata:    4,
	apiHandshake:   1,
	apiVersions:    0,
	apiAuthorise:   0,
}

// frameLimit is the largest response evic will read: a fetch is asked
// for a quarter of it, and a first batch larger than that still fits.
const frameLimit = 64 << 20

var errShort = errors.New("the broker's answer is shorter than it says")

// writer builds a request.
type writer struct{ b []byte }

func (w *writer) int8(v byte)   { w.b = append(w.b, v) }
func (w *writer) int16(v int16) { w.b = binary.BigEndian.AppendUint16(w.b, uint16(v)) } //nolint:gosec // the wire's two's complement
func (w *writer) int32(v int32) { w.b = binary.BigEndian.AppendUint32(w.b, uint32(v)) } //nolint:gosec // the wire's two's complement
func (w *writer) int64(v int64) { w.b = binary.BigEndian.AppendUint64(w.b, uint64(v)) } //nolint:gosec // the wire's two's complement

func (w *writer) str(s string) {
	w.int16(int16(len(s))) //nolint:gosec // names are checked to be short
	w.b = append(w.b, s...)
}

func (w *writer) bytes(b []byte) {
	w.int32(int32(len(b))) //nolint:gosec // credentials, a few hundred bytes
	w.b = append(w.b, b...)
}

// reader takes a response apart. The first thing that does not fit
// sets err, and everything after reads as zero.
type reader struct {
	b   []byte
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > len(r.b) {
		r.err = errShort
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) int16() int16 {
	if b := r.take(2); b != nil {
		return int16(binary.BigEndian.Uint16(b)) //nolint:gosec // the wire's two's complement
	}
	return 0
}

func (r *reader) int32() int32 {
	if b := r.take(4); b != nil {
		return int32(binary.BigEndian.Uint32(b)) //nolint:gosec // the wire's two's complement
	}
	return 0
}

func (r *reader) int64() int64 {
	if b := r.take(8); b != nil {
		return int64(binary.BigEndian.Uint64(b)) //nolint:gosec // the wire's two's complement
	}
	return 0
}

// str reads a string; a null one reads as empty.
func (r *reader) str() string {
	n := r.int16()
	if n < 0 {
		return ""
	}
	return string(r.take(int(n)))
}

// bytes reads a byte array; a null one reads as none.
func (r *reader) bytes() []byte {
	n := r.int32()
	if n < 0 {
		return nil
	}
	return r.take(int(n))
}

// count reads the length of an array; a null array has none. No array
// has more elements than there are bytes left to hold them.
func (r *reader) count() int {
	n := int(r.int32())
	if n < 0 {
		return 0
	}
	if n > len(r.b) {
		r.err = errShort
		return 0
	}
	return n
}

// varint reads the zigzag variable-length integer records are built of.
func (r *reader) varint() int64 {
	var u uint64
	for shift := uint(0); shift < 64; shift += 7 {
		b := r.take(1)
		if b == nil {
			return 0
		}
		u |= uint64(b[0]&0x7f) << shift
		if b[0]&0x80 == 0 {
			return int64(u>>1) ^ -int64(u&1) //nolint:gosec // zigzag decoding
		}
	}
	r.err = errors.New("a record holds a number that never ends")
	return 0
}

// conn is one connection to a broker. A caller makes one request at a
// time on it.
type conn struct {
	net.Conn
	br   *bufio.Reader
	addr string
	corr int32
}

// call sends one request and reads its response, within wait.
func (c *conn) call(api int16, body []byte, wait time.Duration) (*reader, error) {
	c.corr++
	var w writer
	w.int32(0) // the size, once it is known
	w.int16(api)
	w.int16(versions[api])
	w.int32(c.corr)
	w.str("evic")
	w.b = append(w.b, body...)
	binary.BigEndian.PutUint32(w.b, uint32(len(w.b)-4)) //nolint:gosec // a request is a few kilobytes
	_ = c.SetDeadline(time.Now().Add(wait))
	if _, err := c.Write(w.b); err != nil {
		return nil, err
	}
	var head [4]byte
	if _, err := io.ReadFull(c.br, head[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(head[:])
	if size < 4 || size > frameLimit {
		return nil, fmt.Errorf("the broker sent a response of %d bytes, which evic will not take", size)
	}
	// Read as it arrives: the size is the broker's word, and not one to
	// allocate on before the bytes are there.
	raw, err := io.ReadAll(io.LimitReader(c.br, int64(size)))
	if err != nil {
		return nil, err
	}
	if len(raw) != int(size) {
		return nil, io.ErrUnexpectedEOF
	}
	r := &reader{b: raw}
	if got := r.int32(); got != c.corr {
		return nil, errors.New("the broker answered a request evic did not make")
	}
	return r, nil
}

// problem puts a broker's error code into words.
func problem(code int16) error {
	if text, ok := codes[code]; ok {
		return errors.New(text)
	}
	return fmt.Errorf("the broker answered with error %d", code)
}

var codes = map[int16]string{
	1:  "the offset evic had reached is no longer there: the topic's retention removed it",
	3:  "the topic does not exist on the cluster",
	5:  "a partition has no leader just now",
	6:  "the partition's leader moved to another broker, and evic does not follow it: start evic again",
	9:  "the broker is not a replica of the partition just now",
	29: "the topic may not be read with these credentials",
	31: "the cluster may not be used with these credentials",
	33: "the broker does not offer that SASL mechanism",
	34: "the broker expected a different step of the SASL exchange",
	35: "the broker does not speak a version of the protocol evic does",
	58: "the broker refused the username and password",
	76: "the topic holds zstd-compressed messages, which evic cannot read: gzip, snappy and lz4 it can",
}
