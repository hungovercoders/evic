package kafka

import (
	"bufio"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

// plainBatch is an uncompressed batch of n records from base, each with
// the one-byte value "x".
func plainBatch(base int64, n int) []byte {
	var records []byte
	for i := range n {
		rec := []byte{0, 0}
		rec = binary.AppendVarint(rec, int64(i)) // the offset, from base
		rec = binary.AppendVarint(rec, -1)       // no key
		rec = binary.AppendVarint(rec, 1)
		rec = append(rec, 'x')
		rec = binary.AppendVarint(rec, 0) // no headers
		records = binary.AppendVarint(records, int64(len(rec)))
		records = append(records, rec...)
	}
	b := make([]byte, batchHead+batchFixed, batchHead+batchFixed+len(records))
	binary.BigEndian.PutUint64(b, uint64(base))                        //nolint:gosec // a test's offset
	binary.BigEndian.PutUint32(b[8:], uint32(batchFixed+len(records))) //nolint:gosec // a test's batch
	b[batchHead+4] = 2                                                 // the format
	binary.BigEndian.PutUint32(b[batchHead+11:], uint32(n-1))          //nolint:gosec // the last offset, from base
	return append(b, records...)
}

func TestAFetchStopsAtItsBudget(t *testing.T) {
	p := &partition{topic: "payments"}
	raw := append(plainBatch(0, fetchRecords+10), plainBatch(fetchRecords+10, 5)...)
	spent := &budget{}
	msgs, err := readBatches(raw, p, time.Now(), spent)
	if err != nil || len(msgs) != fetchRecords || p.offset != fetchRecords {
		t.Fatalf("the first fetch: %d messages, offset %d, %v", len(msgs), p.offset, err)
	}
	// A second partition of the same fetch gets nothing: the budget is
	// the fetch's, and its offset stays where it was.
	other := &partition{topic: "orders"}
	if msgs, err := readBatches(plainBatch(0, 3), other, time.Now(), spent); err != nil || len(msgs) != 0 || other.offset != 0 {
		t.Errorf("after the budget: %d messages, offset %d, %v", len(msgs), other.offset, err)
	}
	// The next fetch is sent the same batches again, and takes the rest.
	msgs, err = readBatches(raw, p, time.Now(), &budget{})
	if err != nil || len(msgs) != 15 || p.offset != fetchRecords+15 {
		t.Errorf("the second fetch: %d messages, offset %d, %v", len(msgs), p.offset, err)
	}
}

func TestAValueDoesNotHoldItsBatch(t *testing.T) {
	raw := plainBatch(0, 1)
	msgs, err := readBatches(raw, &partition{topic: "payments"}, time.Now(), &budget{})
	if err != nil || len(msgs) != 1 {
		t.Fatalf("%d messages, %v", len(msgs), err)
	}
	if cap(msgs[0].Body) > 8 {
		t.Errorf("the value's slice has room for %d bytes: it is part of the batch", cap(msgs[0].Body))
	}
}

func TestAResponseIsNotAllocatedOnItsHeader(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	go func() {
		buf := make([]byte, 64)
		_, _ = server.Read(buf)
		_, _ = server.Write([]byte{0x7f, 0xff, 0xff, 0xff}) // 2 GiB to come, it says
		_ = server.Close()
	}()
	c := &conn{Conn: client, br: bufio.NewReader(client)}
	if _, err := c.call(apiVersions, nil, time.Second); err == nil {
		t.Error("a response of 2 GiB was taken")
	}
}

func FuzzBatches(f *testing.F) {
	f.Add(plainBatch(0, 3))
	f.Add(make([]byte, 61))
	f.Fuzz(func(t *testing.T, raw []byte) {
		p := &partition{topic: "payments"}
		msgs, _ := readBatches(raw, p, time.Now(), &budget{})
		if len(msgs) > fetchRecords {
			t.Errorf("%d messages from one fetch", len(msgs))
		}
	})
}

func FuzzSnappy(f *testing.F) {
	f.Add([]byte{0x05, 0x10, 'h', 'e', 'l', 'l', 'o'})
	f.Fuzz(func(t *testing.T, raw []byte) {
		if out, err := unsnappy(raw); err == nil && len(out) > inflated {
			t.Errorf("%d bytes from snappy", len(out))
		}
	})
}

func FuzzLZ4(f *testing.F) {
	f.Add([]byte{0x04, 0x22, 0x4d, 0x18, 0x60, 0x40, 0x82, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, raw []byte) {
		if out, err := unlz4(raw); err == nil && len(out) > inflated {
			t.Errorf("%d bytes from lz4", len(out))
		}
	})
}

func TestCaution(t *testing.T) {
	login := func(mechanism string) func(string) string {
		return func(name string) string {
			return map[string]string{"KAFKA_USERNAME": "evic", "KAFKA_PASSWORD": "secret", "KAFKA_SASL_MECHANISM": mechanism}[name]
		}
	}
	for _, c := range []struct {
		brokers string
		env     func(string) string
		want    bool
	}{
		{"kafka.example.com:9092", login("PLAIN"), true},
		{"localhost:9092,kafka-2:9092", login(""), true}, // PLAIN is what a user with no mechanism gets
		{"tls://kafka.example.com:9093", login("PLAIN"), false},
		{"localhost:9092", login("PLAIN"), false},
		{"kafka.example.com:9092", login("SCRAM-SHA-256"), false}, // the password is not sent
		{"kafka.example.com:9092", noEnv, false},
	} {
		a, err := New(Options{Brokers: c.brokers, Topics: []string{"payments"}, Env: c.env})
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Caution() != ""; got != c.want {
			t.Errorf("%s: caution %q", c.brokers, a.Caution())
		}
	}
}

// answer is a conn whose broker answers the first request with body,
// after the correlation id.
func answer(t *testing.T, body []byte) *conn {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	go func() {
		buf := make([]byte, 256)
		_, _ = server.Read(buf)
		out := binary.BigEndian.AppendUint32(nil, uint32(4+len(body))) //nolint:gosec // a test's frame
		out = binary.BigEndian.AppendUint32(out, 1)
		_, _ = server.Write(append(out, body...))
		_ = server.Close()
	}()
	return &conn{Conn: client, br: bufio.NewReader(client)}
}

// A count is the broker's word. One far beyond the cluster it could be
// is refused, and null entries, which cost the broker two bytes each,
// are not kept by the million.
func TestACountIsNotTakenOnTrust(t *testing.T) {
	nulls := make([]byte, 200_000)
	for i := range nulls {
		nulls[i] = 0xff
	}
	metadata := binary.BigEndian.AppendUint32(make([]byte, 4), maxBrokers+1) // no throttling, then the count
	if _, _, err := answer(t, append(metadata, nulls...)).partitions([]string{"payments"}); err == nil {
		t.Error("metadata naming more brokers than evic keeps was taken")
	}
	refusal := binary.BigEndian.AppendUint32([]byte{0, 33}, 90_000) // unsupported mechanism, and what is offered
	err := answer(t, append(refusal, nulls...)).login("PLAIN", "u", "p")
	if err == nil || len(err.Error()) > 1_000 {
		t.Errorf("a refusal offering 90,000 mechanisms: %v", err)
	}
}
