// Records: the batches a fetch returns (the format of Kafka 0.11 and
// later), and the three compressions evic reads them through.

package kafka

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

const (
	// batchHead is a batch's offset and length, which come before
	// everything the length counts.
	batchHead = 12
	// batchFixed is the rest of a batch's header, up to its records.
	batchFixed = 49
	// inflated is the most one batch may decompress to.
	inflated = 64 << 20

	controlBatch = 0x20
)

// readBatches reads the record batches of one partition's fetch into
// messages, and moves the partition's offset past them. A batch cut
// short at the end is left for the next fetch. The messages of the
// batches before one that cannot be read are returned with the error.
func readBatches(raw []byte, p *partition, now time.Time) ([]broker.Message, error) {
	var out []broker.Message
	for len(raw) >= batchHead {
		base := int64(binary.BigEndian.Uint64(raw))          //nolint:gosec // an offset, never negative
		size := int(int32(binary.BigEndian.Uint32(raw[8:]))) //nolint:gosec // the wire's two's complement
		if len(raw) > batchHead+4 && raw[batchHead+4] != 2 {
			return out, oldFormat(p)
		}
		if size < batchFixed {
			return out, errors.New("a record batch is too short to be one")
		}
		if size > len(raw)-batchHead {
			break
		}
		b := raw[batchHead : batchHead+size]
		raw = raw[batchHead+size:]
		attrs := binary.BigEndian.Uint16(b[9:])
		last := int64(int32(binary.BigEndian.Uint32(b[11:]))) //nolint:gosec // the wire's two's complement
		if attrs&controlBatch == 0 {
			records, err := inflate(attrs&7, b[batchFixed:])
			if err != nil {
				return out, fmt.Errorf("%s partition %d: %w", p.topic, p.id, err)
			}
			msgs, err := readRecords(records, base, p, now)
			if err != nil {
				return out, fmt.Errorf("%s partition %d: %w", p.topic, p.id, err)
			}
			out = append(out, msgs...)
		}
		if next := base + last + 1; next > p.offset {
			p.offset = next
		}
	}
	return out, nil
}

func oldFormat(p *partition) error {
	return fmt.Errorf("%s partition %d holds messages in a format from before Kafka 0.11, which evic does not read", p.topic, p.id)
}

// readRecords reads the records of one batch. A batch can start before
// the offset asked for; what is before it has been heard already.
func readRecords(raw []byte, base int64, p *partition, now time.Time) ([]broker.Message, error) {
	var out []broker.Message
	r := &reader{b: raw}
	for len(r.b) > 0 && r.err == nil {
		rec := &reader{b: r.take(int(r.varint()))}
		if r.err != nil {
			break
		}
		rec.take(1)  // attributes: none are defined
		rec.varint() // the timestamp, as a difference from the batch's
		offset := base + rec.varint()
		rec.take(length(rec)) // the key
		m := broker.Message{Body: rec.take(length(rec)), Attributes: map[string]string{}, Received: now}
		for n := rec.varint(); n > 0 && rec.err == nil; n-- {
			name := strings.ToLower(string(rec.take(length(rec))))
			value := string(rec.take(length(rec)))
			if _, seen := m.Attributes[name]; !seen {
				m.Attributes[name] = value
			}
		}
		if rec.err != nil {
			return nil, errors.New("a record cannot be read")
		}
		if offset < p.offset {
			continue
		}
		m.Attributes[broker.AttrSubject] = p.topic
		out = append(out, m)
	}
	if r.err != nil {
		return nil, errors.New("a record batch cannot be read")
	}
	return out, nil
}

// length reads the size before a key, a value or a header; a null one
// has none.
func length(r *reader) int {
	n := r.varint()
	if n < 0 {
		return 0
	}
	return int(n)
}

// inflate undoes a batch's compression.
func inflate(codec uint16, raw []byte) ([]byte, error) {
	switch codec {
	case 0:
		return raw, nil
	case 1:
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("gzip: %w", err)
		}
		out, err := io.ReadAll(io.LimitReader(zr, inflated+1))
		if err != nil {
			return nil, fmt.Errorf("gzip: %w", err)
		}
		if len(out) > inflated {
			return nil, errTooLarge
		}
		return out, nil
	case 2:
		return unsnappy(raw)
	case 3:
		return unlz4(raw)
	case 4:
		return nil, problem(76)
	}
	return nil, fmt.Errorf("a record batch is compressed in a way evic does not know (%d)", codec)
}

var errTooLarge = errors.New("a record batch decompresses to more than evic will hold")
