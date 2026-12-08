// LZ4, decompression only, from its frame and block format
// descriptions. Checksums are skipped: TCP and the broker have checked
// the bytes already.

package kafka

import (
	"encoding/binary"
	"errors"
)

var errLZ4 = errors.New("lz4: the compressed data is corrupt")

const lz4Magic = 0x184D2204

func unlz4(raw []byte) ([]byte, error) {
	if len(raw) < 7 || binary.LittleEndian.Uint32(raw) != lz4Magic {
		return nil, errLZ4
	}
	flags := raw[4]
	head, ok := lz4Header(raw)
	if !ok {
		return nil, errLZ4
	}
	raw = raw[head:]
	var out []byte
	for {
		if len(raw) < 4 {
			return nil, errLZ4
		}
		size := binary.LittleEndian.Uint32(raw)
		raw = raw[4:]
		if size == 0 {
			return out, nil
		}
		stored := size&0x80000000 != 0
		n := int(size & 0x7fffffff)
		if n > len(raw) {
			return nil, errLZ4
		}
		if stored {
			out = append(out, raw[:n]...)
		} else {
			var err error
			if out, err = lz4Block(out, raw[:n]); err != nil {
				return nil, err
			}
		}
		if len(out) > inflated {
			return nil, errTooLarge
		}
		raw = raw[n:]
		if flags&0x10 != 0 { // each block has a checksum
			if len(raw) < 4 {
				return nil, errLZ4
			}
			raw = raw[4:]
		}
	}
}

// lz4Header says how long the frame's header is, when it is one evic
// reads.
func lz4Header(raw []byte) (int, bool) {
	flags := raw[4]
	head := 7 // the magic, the flags, the block size and the header's checksum
	if flags&0x08 != 0 {
		head += 8 // the content's size
	}
	if flags&0x01 != 0 {
		head += 4 // a dictionary's ID
	}
	return head, flags>>6 == 1 && len(raw) >= head
}

// lz4Block appends one decompressed block to out. A match may reach
// back into the blocks before it.
func lz4Block(out, raw []byte) ([]byte, error) {
	for len(raw) > 0 {
		token := raw[0]
		raw = raw[1:]
		size, rest, ok := lz4Length(int(token>>4), raw)
		if !ok || size > len(rest) {
			return nil, errLZ4
		}
		out = append(out, rest[:size]...)
		raw = rest[size:]
		if len(raw) == 0 {
			return out, nil // the last sequence is literals alone
		}
		if len(raw) < 2 {
			return nil, errLZ4
		}
		offset := int(binary.LittleEndian.Uint16(raw))
		size, raw, ok = lz4Length(int(token&0x0f), raw[2:])
		size += 4
		if !ok || offset == 0 || offset > len(out) || len(out)+size > inflated {
			return nil, errLZ4
		}
		for from := len(out) - offset; size > 0; size, from = size-1, from+1 {
			out = append(out, out[from])
		}
	}
	return out, nil
}

// lz4Length finishes a length that began in a token's four bits: 15
// there means more follows, a byte at a time, until one is not 255.
func lz4Length(size int, raw []byte) (int, []byte, bool) {
	if size < 15 {
		return size, raw, true
	}
	for len(raw) > 0 {
		b := raw[0]
		raw = raw[1:]
		size += int(b)
		if size > inflated {
			return 0, nil, false
		}
		if b != 255 {
			return size, raw, true
		}
	}
	return 0, nil, false
}
