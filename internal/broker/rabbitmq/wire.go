package rabbitmq

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"time"
)

// The kinds of frame AMQP 0-9-1 has, and the octet that ends each.
const (
	frameMethod    = 1
	frameHeader    = 2
	frameBody      = 3
	frameHeartbeat = 8
	frameEnd       = 0xCE
)

// greeting is what a client sends first: the protocol and its version.
const greeting = "AMQP\x00\x00\x09\x01"

// A method is its class and its number within the class.
type method uint32

func id(class, number uint16) method { return method(class)<<16 | method(number) }

// The methods evic sends and reads.
var (
	connectionStart   = id(10, 10)
	connectionStartOK = id(10, 11)
	connectionTune    = id(10, 30)
	connectionTuneOK  = id(10, 31)
	connectionOpen    = id(10, 40)
	connectionOpenOK  = id(10, 41)
	connectionClose   = id(10, 50)
	connectionCloseOK = id(10, 51)
	channelOpen       = id(20, 10)
	channelOpenOK     = id(20, 11)
	channelClose      = id(20, 40)
	queueDeclare      = id(50, 10)
	queueDeclareOK    = id(50, 11)
	queueBind         = id(50, 20)
	queueBindOK       = id(50, 21)
	basicConsume      = id(60, 20)
	basicConsumeOK    = id(60, 21)
	basicCancel       = id(60, 30)
	basicDeliver      = id(60, 60)
)

// frame is one frame as it travels.
type frame struct {
	kind    byte
	channel uint16
	payload []byte
}

// readFrame reads one frame, refusing one larger than limit.
func readFrame(br *bufio.Reader, limit uint32) (frame, error) {
	var head [7]byte
	if _, err := io.ReadFull(br, head[:]); err != nil {
		return frame{}, err
	}
	// A broker that speaks another version answers with the protocol
	// header it wants in place of a frame.
	if string(head[:4]) == greeting[:4] {
		return frame{}, errors.New("the broker does not speak AMQP 0-9-1")
	}
	size := binary.BigEndian.Uint32(head[3:])
	if size > limit {
		return frame{}, fmt.Errorf("a frame of %d bytes is larger than the %d agreed", size, limit)
	}
	body := make([]byte, int(size)+1) // as an int: size+1 would wrap at the largest uint32
	if _, err := io.ReadFull(br, body); err != nil {
		return frame{}, err
	}
	if body[size] != frameEnd {
		return frame{}, errors.New("a frame does not end where it says it does")
	}
	return frame{kind: head[0], channel: binary.BigEndian.Uint16(head[1:]), payload: body[:size]}, nil
}

// encode lays a frame out as bytes.
func (f frame) encode() []byte {
	out := make([]byte, 0, len(f.payload)+8)
	out = append(out, f.kind)
	out = binary.BigEndian.AppendUint16(out, f.channel)
	out = binary.BigEndian.AppendUint32(out, uint32(len(f.payload))) //nolint:gosec // evic's own frames are a few hundred bytes
	out = append(out, f.payload...)
	return append(out, frameEnd)
}

// writer builds a method's arguments.
type writer struct{ b []byte }

func call(m method) *writer {
	return &writer{b: binary.BigEndian.AppendUint32(nil, uint32(m))}
}

func (w *writer) octet(v byte) *writer   { w.b = append(w.b, v); return w }
func (w *writer) short(v uint16) *writer { w.b = binary.BigEndian.AppendUint16(w.b, v); return w }
func (w *writer) long(v uint32) *writer  { w.b = binary.BigEndian.AppendUint32(w.b, v); return w }

// shortstr writes a string of at most 255 bytes; New has checked every
// one evic sends.
func (w *writer) shortstr(s string) *writer {
	w.b = append(w.b, byte(len(s))) //nolint:gosec // checked to fit by New
	w.b = append(w.b, s...)
	return w
}

func (w *writer) longstr(s string) *writer {
	w.long(uint32(len(s))) //nolint:gosec // a username and password, or a few properties
	w.b = append(w.b, s...)
	return w
}

// table writes a field table whose values are strings, booleans and
// tables of the same, which is all evic has to say.
func (w *writer) table(fields ...field) *writer {
	inner := &writer{}
	for _, f := range fields {
		inner.shortstr(f.name)
		switch v := f.value.(type) {
		case string:
			inner.octet('S').longstr(v)
		case bool:
			bit := byte(0)
			if v {
				bit = 1
			}
			inner.octet('t').octet(bit)
		case []field:
			inner.octet('F').table(v...)
		}
	}
	return w.longstr(string(inner.b))
}

// field is one entry of a table evic writes.
type field struct {
	name  string
	value any
}

// reader takes a method's arguments, or a content header, apart. Its
// error is sticky: read everything, then ask once.
type reader struct {
	b   []byte
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil || n < 0 || n > len(r.b) {
		r.err = errors.New("the broker sent less than it said it would")
		return make([]byte, max(n, 0))
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) octet() byte      { return r.take(1)[0] }
func (r *reader) short() uint16    { return binary.BigEndian.Uint16(r.take(2)) }
func (r *reader) long() uint32     { return binary.BigEndian.Uint32(r.take(4)) }
func (r *reader) longlong() uint64 { return binary.BigEndian.Uint64(r.take(8)) }
func (r *reader) shortstr() string { return string(r.take(int(r.octet()))) }
func (r *reader) longstr() string  { return string(r.take(r.size())) }
func (r *reader) method() method   { return method(r.long()) }
func (r *reader) sub() *reader     { return &reader{b: r.take(r.size()), err: r.err} }
func (r *reader) skip(n int)       { r.take(n) }
func (r *reader) signed(n int) int64 {
	raw := r.take(n)
	var v uint64
	for _, b := range raw {
		v = v<<8 | uint64(b)
	}
	shift := 64 - 8*n
	return int64(v<<shift) >> shift //nolint:gosec // sign-extending an n-byte integer is the point
}

// size reads a four-byte length that has to fit in what is left.
func (r *reader) size() int {
	n := r.long()
	if int64(n) > int64(len(r.b)) {
		r.err = errors.New("the broker sent less than it said it would")
		return 0
	}
	return int(n)
}

// table reads a field table as text: a header's value is whatever its
// type is, and evic compares headers as strings. A table or an array
// inside it has no one string, and is left out.
func (r *reader) table() map[string]string {
	out := map[string]string{}
	t := r.sub()
	for len(t.b) > 0 && t.err == nil {
		name := t.shortstr()
		if value, ok := t.value(); ok {
			out[name] = value
		}
	}
	if t.err != nil {
		r.err = t.err
	}
	return out
}

// value reads one field of a table, in RabbitMQ's reading of the types.
func (r *reader) value() (string, bool) {
	switch kind := r.octet(); kind {
	case 't':
		return strconv.FormatBool(r.octet() != 0), true
	case 'S', 'x':
		return r.longstr(), true
	case 'T':
		return time.Unix(r.signed(8), 0).UTC().Format(time.RFC3339), true
	case 'D':
		r.skip(5)
	case 'F', 'A':
		r.skip(r.size())
	case 'V':
	default:
		if text, ok := r.number(kind); ok {
			return text, true
		}
		r.err = fmt.Errorf("a header has a type evic does not know (%q)", kind)
	}
	return "", false
}

// number reads a field that is a number, as its digits.
func (r *reader) number(kind byte) (string, bool) {
	switch kind {
	case 'b':
		return strconv.FormatInt(r.signed(1), 10), true
	case 'B':
		return strconv.FormatUint(uint64(r.octet()), 10), true
	case 's':
		return strconv.FormatInt(r.signed(2), 10), true
	case 'u':
		return strconv.FormatUint(uint64(r.short()), 10), true
	case 'I':
		return strconv.FormatInt(r.signed(4), 10), true
	case 'i':
		return strconv.FormatUint(uint64(r.long()), 10), true
	case 'l':
		return strconv.FormatInt(r.signed(8), 10), true
	case 'f':
		return strconv.FormatFloat(float64(math.Float32frombits(r.long())), 'g', -1, 32), true
	case 'd':
		return strconv.FormatFloat(math.Float64frombits(r.longlong()), 'g', -1, 64), true
	}
	return "", false
}
