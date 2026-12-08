// Snappy, decompression only, from its format description. Kafka's
// Java client wraps the blocks in a framing of its own (xerial's);
// other clients send one bare block.

package kafka

import (
	"bytes"
	"encoding/binary"
	"errors"
)

var (
	xerial    = []byte{0x82, 'S', 'N', 'A', 'P', 'P', 'Y', 0}
	errSnappy = errors.New("snappy: the compressed data is corrupt")
)

func unsnappy(raw []byte) ([]byte, error) {
	if !bytes.HasPrefix(raw, xerial) {
		return snappyBlock(nil, raw)
	}
	raw = raw[len(xerial):]
	if len(raw) < 8 {
		return nil, errSnappy
	}
	raw = raw[8:] // the framing's version and the oldest that reads it
	var out []byte
	for len(raw) > 0 {
		if len(raw) < 4 {
			return nil, errSnappy
		}
		n := int(binary.BigEndian.Uint32(raw))
		raw = raw[4:]
		if n > len(raw) {
			return nil, errSnappy
		}
		var err error
		if out, err = snappyBlock(out, raw[:n]); err != nil {
			return nil, err
		}
		raw = raw[n:]
	}
	return out, nil
}

// snappyBlock appends one decompressed block to out. A copy reaches
// back only into its own block.
func snappyBlock(out, raw []byte) ([]byte, error) {
	size, n := binary.Uvarint(raw)
	if n <= 0 || size > inflated || uint64(len(out))+size > inflated {
		return nil, errTooLarge
	}
	want := int(size) //nolint:gosec // just checked to be small
	raw = raw[n:]
	start := len(out)
	for len(raw) > 0 {
		tag := raw[0]
		raw = raw[1:]
		var size, offset int
		var ok bool
		if tag&3 == 0 {
			if size, raw, ok = snappyLiteral(tag, raw); !ok || size > len(raw) {
				return nil, errSnappy
			}
			out = append(out, raw[:size]...)
			raw = raw[size:]
			continue
		}
		if size, offset, raw, ok = snappyCopy(tag, raw); !ok || offset == 0 || offset > len(out)-start {
			return nil, errSnappy
		}
		if len(out)-start+size > want {
			return nil, errSnappy
		}
		for from := len(out) - offset; size > 0; size, from = size-1, from+1 {
			out = append(out, out[from])
		}
	}
	if len(out)-start != want {
		return nil, errSnappy
	}
	return out, nil
}

// snappyLiteral reads how long a literal is: in the tag itself up to
// 60 bytes, and in the one to four bytes after it beyond that.
func snappyLiteral(tag byte, raw []byte) (size int, rest []byte, ok bool) {
	size = int(tag >> 2)
	if size < 60 {
		return size + 1, raw, true
	}
	extra := size - 59
	if extra > len(raw) {
		return 0, nil, false
	}
	size = 0
	for i := extra - 1; i >= 0; i-- {
		size = size<<8 | int(raw[i])
	}
	return size + 1, raw[extra:], true
}

// snappyCopy reads a copy's length and how far back it starts.
func snappyCopy(tag byte, raw []byte) (size, offset int, rest []byte, ok bool) {
	switch tag & 3 {
	case 1:
		if len(raw) < 1 {
			return 0, 0, nil, false
		}
		return 4 + int(tag>>2&7), int(tag>>5)<<8 | int(raw[0]), raw[1:], true
	case 2:
		if len(raw) < 2 {
			return 0, 0, nil, false
		}
		return 1 + int(tag>>2), int(binary.LittleEndian.Uint16(raw)), raw[2:], true
	}
	if len(raw) < 4 {
		return 0, 0, nil, false
	}
	return 1 + int(tag>>2), int(binary.LittleEndian.Uint32(raw)), raw[4:], true
}
