package kafka

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
	"github.com/hungovercoders/evic/internal/broker/kafka/kafkatest"
)

func noEnv(string) string { return "" }

func env(pairs ...string) func(string) string {
	return func(name string) string {
		for i := 0; i < len(pairs); i += 2 {
			if pairs[i] == name {
				return pairs[i+1]
			}
		}
		return ""
	}
}

func cluster(t *testing.T, c kafkatest.Config) *kafkatest.Cluster {
	t.Helper()
	if c.Topics == nil {
		c.Topics = map[string]int{"payments": 1}
	}
	k, err := kafkatest.Start(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(k.Close)
	return k
}

func open(t *testing.T, o Options) *Adapter {
	t.Helper()
	a, err := tryOpen(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(context.Background()) })
	return a
}

func tryOpen(o Options) (*Adapter, error) {
	if o.Env == nil {
		o.Env = noEnv
	}
	if o.Topics == nil {
		o.Topics = []string{"payments"}
	}
	a, err := New(o)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a, a.Open(ctx)
}

// receive collects messages until there are n of them.
func receive(t *testing.T, a *Adapter, n int) []broker.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out []broker.Message
	for len(out) < n {
		msgs, err := a.Receive(ctx)
		if err != nil {
			t.Fatalf("after %d of %d messages: %v", len(out), n, err)
		}
		out = append(out, msgs...)
	}
	return out
}

func bodies(msgs []broker.Message) string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, string(m.Body))
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// Open returns only once it knows where each partition ends, so what
// was there before is left alone and what is produced the moment it
// returns is caught.
func TestOpenReadsFromWhereTheTopicEnds(t *testing.T) {
	k := cluster(t, kafkatest.Config{})
	k.Publish("payments", 0, `{"old":true}`)
	a := open(t, Options{Brokers: k.Addr()})
	k.Publish("payments", 0, `{"paymentId":"p-1"}`)
	msgs := receive(t, a, 1)
	if len(msgs) != 1 || string(msgs[0].Body) != `{"paymentId":"p-1"}` || msgs[0].Attributes[broker.AttrSubject] != "payments" {
		t.Errorf("got %+v", msgs)
	}
	if msgs[0].Received.IsZero() {
		t.Error("no time of receipt")
	}
	k.Publish("payments", 0, `{"paymentId":"p-2"}`)
	if got := bodies(receive(t, a, 1)); got != `{"paymentId":"p-2"}` {
		t.Errorf("the next fetch gave %s", got)
	}
}

func TestHeadersBecomeAttributes(t *testing.T) {
	k := cluster(t, kafkatest.Config{})
	a := open(t, Options{Brokers: k.Addr()})
	k.Publish("payments", 0, `{}`, kafkatest.Header{Name: "ce_Type", Value: "PaymentSettled"}, kafkatest.Header{Name: "ce_type", Value: "second"},
		kafkatest.Header{Name: broker.AttrSubject, Value: "forged"})
	m := receive(t, a, 1)[0]
	if m.Attributes["ce_type"] != "PaymentSettled" || m.Attributes[broker.AttrSubject] != "payments" {
		t.Errorf("attributes: %v", m.Attributes)
	}
}

// Every partition of every topic is read, whichever broker leads it.
func TestReadsEveryPartitionFromItsLeader(t *testing.T) {
	k := cluster(t, kafkatest.Config{Brokers: 3, Topics: map[string]int{"payments": 4, "refunds": 2, "orders": 1}})
	a := open(t, Options{Brokers: "127.0.0.1:1," + k.Addr(), Topics: []string{"payments", "refunds"}})
	for p := range 4 {
		k.Publish("payments", p, "p"+string(rune('0'+p)))
	}
	k.Publish("refunds", 1, "r1")
	k.Publish("orders", 0, "not asked for")
	if got := bodies(receive(t, a, 5)); got != "p0 p1 p2 p3 r1" {
		t.Errorf("got %s", got)
	}
}

func TestCompressedBatchesAreRead(t *testing.T) {
	for _, codec := range []string{"gzip", "snappy", "lz4"} {
		k := cluster(t, kafkatest.Config{Compression: codec})
		a := open(t, Options{Brokers: k.Addr()})
		long := strings.Repeat("payments ", 40)
		k.Publish("payments", 0, long)
		if got := bodies(receive(t, a, 1)); got != long {
			t.Errorf("%s: got %q", codec, got)
		}
	}
}

func TestLogsIn(t *testing.T) {
	for _, mechanism := range []string{plain, scram256} {
		k := cluster(t, kafkatest.Config{User: "evic", Password: "s3cret", Mechanism: mechanism})
		a := open(t, Options{Brokers: k.Addr(), Env: env("KAFKA_USERNAME", "evic", "KAFKA_PASSWORD", "s3cret", "KAFKA_SASL_MECHANISM", strings.ToLower(mechanism))})
		k.Publish("payments", 0, "in")
		if got := bodies(receive(t, a, 1)); got != "in" {
			t.Errorf("%s: got %q", mechanism, got)
		}

		_, err := tryOpen(Options{Brokers: k.Addr(), Env: env("KAFKA_USERNAME", "evic", "KAFKA_PASSWORD", "wrong", "KAFKA_SASL_MECHANISM", mechanism)})
		if err == nil || !strings.Contains(err.Error(), "refused the username and password") || strings.Contains(err.Error(), "wrong") {
			t.Errorf("%s with the wrong password: %v", mechanism, err)
		}
		_, err = tryOpen(Options{Brokers: k.Addr()})
		if err == nil || !strings.Contains(err.Error(), "KAFKA_USERNAME") {
			t.Errorf("%s with no credentials: %v", mechanism, err)
		}
	}
	k := cluster(t, kafkatest.Config{User: "evic", Password: "s3cret"})
	_, err := tryOpen(Options{Brokers: k.Addr(), Env: env("KAFKA_USERNAME", "evic", "KAFKA_PASSWORD", "s3cret", "KAFKA_SASL_MECHANISM", scram512)})
	if err == nil || !strings.Contains(err.Error(), "it offers PLAIN") {
		t.Errorf("a mechanism the broker lacks: %v", err)
	}
}

func TestOpenRefuses(t *testing.T) {
	k := cluster(t, kafkatest.Config{})
	if _, err := tryOpen(Options{Brokers: k.Addr(), Topics: []string{"nosuch"}}); err == nil || !strings.Contains(err.Error(), "the topic nosuch: the topic does not exist") {
		t.Errorf("a topic that is not there: %v", err)
	}
	if _, err := tryOpen(Options{Brokers: "127.0.0.1:1"}); err == nil {
		t.Error("a port nothing listens on opened")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, _ := New(Options{Brokers: k.Addr(), Topics: []string{"payments"}, Env: noEnv})
	if err := a.Open(ctx); err != context.Canceled { //nolint:errorlint // the adapter's contract is ctx.Err() itself
		t.Errorf("a cancelled open: %v", err)
	}
}

// A partition whose leader moves, and a broker that goes away, both end
// the run: evic does not carry on with part of what it was asked for.
func TestReceiveFailsWhenTheClusterChanges(t *testing.T) {
	k := cluster(t, kafkatest.Config{})
	a := open(t, Options{Brokers: k.Addr()})
	k.Publish("payments", 0, "last")
	if got := bodies(receive(t, a, 1)); got != "last" {
		t.Fatalf("got %q", got)
	}
	k.Move("payments")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.Receive(ctx); err == nil || !strings.Contains(err.Error(), "leader moved") {
		t.Errorf("after the leader moved: %v", err)
	}

	k = cluster(t, kafkatest.Config{})
	a = open(t, Options{Brokers: k.Addr()})
	k.Drop()
	if _, err := a.Receive(ctx); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("after the broker went away: %v", err)
	}
}

// An adapter given the position another stopped at reads on from there:
// what was produced while neither was connected is caught, once.
func TestResumesFromWhereAnotherStopped(t *testing.T) {
	k := cluster(t, kafkatest.Config{Topics: map[string]int{"payments": 2}, Brokers: 2})
	first := open(t, Options{Brokers: k.Addr()})
	k.Publish("payments", 0, "before")
	if got := bodies(receive(t, first, 1)); got != "before" {
		t.Fatalf("got %q", got)
	}
	if first.Position() != nil {
		t.Error("a position before Close: the offsets are still moving")
	}
	// Read by the adapter or not when it closes, this one is not lost.
	k.Publish("payments", 1, "unclaimed")
	k.Drop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var early []broker.Message
	for {
		msgs, err := first.Receive(ctx)
		if err != nil {
			break
		}
		early = append(early, msgs...)
	}
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	pos := first.Position()
	if pos == nil {
		t.Fatal("no position after Close")
	}

	k.Publish("payments", 0, "while-away-0")
	k.Publish("payments", 1, "while-away-1")
	second := open(t, Options{Brokers: k.Addr(), Resume: pos})
	k.Publish("payments", 0, "after")
	got := append(early, receive(t, second, 4-len(early))...)
	if want := "after unclaimed while-away-0 while-away-1"; bodies(got) != want {
		t.Errorf("across the two adapters: %q, want %q", bodies(got), want)
	}

	// Opening again from the same position repeats it: a failed attempt
	// to reconnect must not use the position up.
	third := open(t, Options{Brokers: k.Addr(), Resume: pos})
	if n := len(receive(t, third, 4-len(early))); n != 4-len(early) {
		t.Errorf("the position gave %d messages the second time", n)
	}
}

// A moved leader is found again by an adapter that resumes.
func TestResumesAfterTheLeaderMoved(t *testing.T) {
	k := cluster(t, kafkatest.Config{})
	first := open(t, Options{Brokers: k.Addr()})
	k.Move("payments")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := first.Receive(ctx); err == nil {
		t.Fatal("no error after the leader moved")
	}
	_ = first.Close(ctx)
	k.Settle("payments")
	k.Publish("payments", 0, "moved")
	second := open(t, Options{Brokers: k.Addr(), Resume: first.Position()})
	if got := bodies(receive(t, second, 1)); got != "moved" {
		t.Errorf("got %q", got)
	}
}

func TestReceiveAndCloseEnd(t *testing.T) {
	k := cluster(t, kafkatest.Config{})
	a := open(t, Options{Brokers: k.Addr()})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := a.Receive(ctx); err != context.DeadlineExceeded { //nolint:errorlint // the adapter's contract is ctx.Err() itself
		t.Errorf("Receive on a quiet topic: %v", err)
	}
	for range 2 {
		if err := a.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	}
	unopened, _ := New(Options{Brokers: "localhost", Topics: []string{"payments"}, Env: noEnv})
	if err := unopened.Close(context.Background()); err != nil {
		t.Errorf("Close before Open: %v", err)
	}
}

func TestNewChecksItsOptions(t *testing.T) {
	a, err := New(Options{Brokers: "one, two:9093", Topics: []string{"payments.v1", "refunds_2-x"}, Env: noEnv})
	if err != nil || strings.Join(a.seeds, " ") != "one:9092 two:9093" || a.secure || a.Name() != "kafka" || len(a.Topics()) != 2 {
		t.Errorf("got %+v, %v", a, err)
	}
	if a, err := New(Options{Brokers: "tls://one,tls://two:9094", Topics: []string{"t"}, Env: env("KAFKA_USERNAME", "u", "KAFKA_PASSWORD", "p")}); err != nil || !a.secure || a.mechanism != plain {
		t.Errorf("tls: %+v, %v", a, err)
	}
	empty := filepath.Join(t.TempDir(), "ca.pem")
	_ = os.WriteFile(empty, []byte("not a certificate"), 0o600)
	for name, o := range map[string]Options{
		"no brokers":                {Topics: []string{"t"}},
		"a URL":                     {Brokers: "http://one:9092", Topics: []string{"t"}},
		"a path":                    {Brokers: "one:9092/x", Topics: []string{"t"}},
		"a port that is not one":    {Brokers: "one:kafka", Topics: []string{"t"}},
		"some TLS and some not":     {Brokers: "tls://one,two", Topics: []string{"t"}},
		"no topic":                  {Brokers: "one"},
		"a topic with a space":      {Brokers: "one", Topics: []string{"pay ments"}},
		"a topic that is a dot":     {Brokers: "one", Topics: []string{"."}},
		"a password and no user":    {Brokers: "one", Topics: []string{"t"}, Env: env("KAFKA_PASSWORD", "p")},
		"a mechanism evic lacks":    {Brokers: "one", Topics: []string{"t"}, Env: env("KAFKA_USERNAME", "u", "KAFKA_SASL_MECHANISM", "GSSAPI")},
		"a CA file that is missing": {Brokers: "one", Topics: []string{"t"}, Env: env("KAFKA_CA", filepath.Join(t.TempDir(), "none.pem"))},
		"a CA file with no CA":      {Brokers: "one", Topics: []string{"t"}, Env: env("KAFKA_CA", empty)},
	} {
		if o.Env == nil {
			o.Env = noEnv
		}
		if _, err := New(o); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The decoders, on data with what the fake cluster never writes:
// copies that reach back, overlapping themselves.
func TestSnappyCopies(t *testing.T) {
	block := []byte{25, 0x08, 'a', 'b', 'c', 0x15, 0x03, // abc, then nine more from three back
		0x0e, 0x06, 0x00, // four from six back
		0xf0, 8, 'x', 'y', 'z', 'x', 'y', 'z', 'x', 'y', 'z'} // a literal with its length after the tag
	const want = "abcabcabcabcabcaxyzxyzxyz"
	if got, err := unsnappy(block); err != nil || string(got) != want {
		t.Errorf("a bare block: %q, %v", got, err)
	}
	framed := append([]byte{0x82, 'S', 'N', 'A', 'P', 'P', 'Y', 0, 0, 0, 0, 1, 0, 0, 0, 1}, binary.BigEndian.AppendUint32(nil, uint32(len(block)))...)
	framed = append(framed, block...)
	framed = append(framed, 0, 0, 0, 4, 2, 0x04, 'd', 'e')
	if got, err := unsnappy(framed); err != nil || string(got) != want+"de" {
		t.Errorf("xerial's framing: %q, %v", got, err)
	}
	for name, bad := range map[string][]byte{
		"a copy from before the start": {4, 0x01, 0x05},
		"a literal cut short":          {4, 0x0c, 'a'},
		"more than it promised":        {1, 0x04, 'a', 'b'},
		"less than it promised":        {5, 0x00, 'a'},
		"a frame cut short":            framed[:len(framed)-3],
	} {
		if _, err := unsnappy(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLZ4Matches(t *testing.T) {
	block := []byte{0x35, 'a', 'b', 'c', 0x03, 0x00, 0x10, 'd'} // abc, nine more from three back, then d
	frame := []byte{0x04, 0x22, 0x4d, 0x18, 0x64, 0x40, 0xa7}
	frame = append(frame, byte(len(block)), 0, 0, 0)
	frame = append(frame, block...)
	frame = append(frame, 2, 0, 0, 0x80, 'e', 'f') // a block stored as it is
	// The third block: one literal, a match of 24 (15 + 5 + 4) from one back, then h.
	third := []byte{0x1f, 'g', 0x01, 0x00, 0x05, 0x10, 'h'}
	frame = append(frame, byte(len(third)), 0, 0, 0)
	frame = append(frame, third...)
	frame = append(frame, 0, 0, 0, 0, 1, 2, 3, 4) // the end, and the content's checksum
	want := "abcabcabcabcdef" + strings.Repeat("g", 25) + "h"
	if got, err := unlz4(frame); err != nil || string(got) != want {
		t.Errorf("got %q, %v", got, err)
	}
	for name, bad := range map[string][]byte{
		"not a frame":              []byte("payments"),
		"a frame with no end":      frame[:len(frame)-8],
		"a match before the start": {0x04, 0x22, 0x4d, 0x18, 0x60, 0x40, 0x82, 3, 0, 0, 0, 0x00, 0x09, 0x00, 0, 0, 0, 0},
	} {
		if _, err := unlz4(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestBatchesEvicCannotRead(t *testing.T) {
	p := &partition{topic: "payments"}
	old := make([]byte, 40)
	old[11] = 28 // the length
	old[16] = 1  // the format before 0.11
	if _, err := readBatches(old, p, time.Now(), &budget{}); err == nil || !strings.Contains(err.Error(), "before Kafka 0.11") {
		t.Errorf("an old batch: %v", err)
	}
	zstd := make([]byte, 61)
	zstd[11] = 49
	zstd[16] = 2
	zstd[22] = 4
	if _, err := readBatches(zstd, p, time.Now(), &budget{}); err == nil || !strings.Contains(err.Error(), "zstd") {
		t.Errorf("a zstd batch: %v", err)
	}
	// A control batch (a transaction's marker) is passed over, and a
	// batch cut short is left for the next fetch.
	control := make([]byte, 61)
	control[11] = 49
	control[16] = 2
	control[22] = 0x20
	msgs, err := readBatches(append(control, control[:30]...), p, time.Now(), &budget{})
	if err != nil || len(msgs) != 0 || p.offset != 1 {
		t.Errorf("a control batch: %v, %v, offset %d", msgs, err, p.offset)
	}
}
