package envelope

import (
	"errors"
	"testing"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

var received = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func read(t *testing.T, body string, attrs map[string]string) (Event, error) {
	t.Helper()
	return Read(broker.Message{Body: []byte(body), Attributes: attrs, Received: received})
}

func TestReadPutsThePayloadUnderData(t *testing.T) {
	want := Event{ID: "e-1", Type: "PaymentSettled", Source: "payments", Time: "2026-12-07T10:00:00Z", Data: []byte(`{"paymentId":"p-1"}`)}
	cases := map[string]struct {
		body  string
		attrs map[string]string
	}{
		"a structured CloudEvent":                    {`{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"payments","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1"}}`, nil},
		"an EventBridge event":                       {`{"version":"0","id":"e-1","detail-type":"PaymentSettled","source":"payments","account":"1","time":"2026-12-07T10:00:00Z","region":"eu-west-2","resources":[],"detail":{"paymentId":"p-1"}}`, nil},
		"a CloudEvent inside an EventBridge event":   {`{"id":"outer","detail-type":"wrapper","source":"bus","time":"2026-01-01T00:00:00Z","detail":{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"payments","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1"}}}`, nil},
		"a binary CloudEvent":                        {`{"paymentId":"p-1"}`, map[string]string{"ce-specversion": "1.0", "ce-id": "e-1", "ce-type": "PaymentSettled", "ce-source": "payments", "ce-time": "2026-12-07T10:00:00Z"}},
		"a binary CloudEvent on Kafka":               {`{"paymentId":"p-1"}`, map[string]string{"ce_specversion": "1.0", "ce_id": "e-1", "ce_type": "PaymentSettled", "ce_source": "payments", "ce_time": "2026-12-07T10:00:00Z"}},
		"a binary CloudEvent over AMQP":              {`{"paymentId":"p-1"}`, map[string]string{"cloudevents:specversion": "1.0", "cloudevents:id": "e-1", "cloudevents:type": "PaymentSettled", "cloudevents:source": "payments", "cloudevents:time": "2026-12-07T10:00:00Z"}},
		"a binary CloudEvent over AMQP, underscored": {`{"paymentId":"p-1"}`, map[string]string{"cloudevents_specversion": "1.0", "cloudevents_id": "e-1", "cloudevents_type": "PaymentSettled", "cloudevents_source": "payments", "cloudevents_time": "2026-12-07T10:00:00Z"}},
		"a time in another zone":                     {`{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"payments","time":"2026-12-07T11:00:00+01:00","data":{"paymentId":"p-1"}}`, nil},
	}
	for name, c := range cases {
		got, err := read(t, c.body, c.attrs)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.ID != want.ID || got.Type != want.Type || got.Source != want.Source || got.Time != want.Time || string(got.Data) != string(want.Data) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
	}
}

func TestReadFillsWhatIsMissing(t *testing.T) {
	got, err := read(t, `{"specversion":"1.0","type":"Ping","source":"s"}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "" || got.Time != "2026-12-07T12:00:00Z" || string(got.Data) != "null" {
		t.Errorf("got %+v, want no id, the received time and null data", got)
	}
	// A CloudEvent in detail takes what it lacks from the envelope around it.
	got, _ = read(t, `{"id":"outer","detail-type":"Outer","source":"bus","time":"2026-12-07T09:00:00Z","detail":{"specversion":"1.0","type":"Inner","data":1}}`, nil)
	if got.ID != "outer" || got.Type != "Inner" || got.Source != "bus" || got.Time != "2026-12-07T09:00:00Z" {
		t.Errorf("got %+v", got)
	}
	got, _ = read(t, `plain text`, map[string]string{"ce-specversion": "1.0", "ce-type": "Note"})
	if string(got.Data) != `"plain text"` {
		t.Errorf("a binary payload that is not JSON became %s, want a JSON string", got.Data)
	}
	got, _ = read(t, `{"specversion":"1.0","type":"Blob","data_base64":"aGk="}`, nil)
	if string(got.Data) != `"aGk="` {
		t.Errorf("data_base64 became %s", got.Data)
	}
}

func TestReadRefuses(t *testing.T) {
	if _, err := read(t, `{"type":"PaymentSettled","data":{}}`, nil); !errors.Is(err, ErrUnknown) {
		t.Errorf("an unknown envelope: %v, want ErrUnknown", err)
	}
	for name, body := range map[string]string{
		"not JSON":                `nope`,
		"an array":                `[1]`,
		"a CloudEvent, no type":   `{"specversion":"1.0","data":{}}`,
		"EventBridge, empty type": `{"detail-type":"","detail":{}}`,
	} {
		if _, err := read(t, body, nil); err == nil {
			t.Errorf("%s was read as an event", name)
		}
	}
	if _, err := read(t, `{}`, map[string]string{"ce-specversion": "1.0"}); err == nil {
		t.Error("a binary CloudEvent with no ce-type was read as an event")
	}
}

// A message with no envelope, on a bus that says where it was published,
// is named after its subject; one that is an envelope keeps its own name.
func TestReadNamesABareMessageAfterItsSubject(t *testing.T) {
	on := map[string]string{broker.AttrSubject: "payments.settled"}
	for body, want := range map[string]string{
		`{"paymentId":"p-1"}`: `{"paymentId":"p-1"}`,
		`[1,2]`:               `[1,2]`,
		`settled`:             `"settled"`,
		``:                    `null`,
	} {
		got, err := read(t, body, on)
		if err != nil {
			t.Errorf("%q: %v", body, err)
			continue
		}
		if got.Type != "payments.settled" || got.ID != "" || got.Source != "" || got.Time != "2026-12-07T12:00:00Z" || string(got.Data) != want {
			t.Errorf("%q: got %+v, want data %s", body, got, want)
		}
	}
	got, err := read(t, `{"specversion":"1.0","type":"PaymentSettled","source":"payments","data":{"paymentId":"p-1"}}`, on)
	if err != nil || got.Type != "PaymentSettled" || got.Source != "payments" {
		t.Errorf("a CloudEvent on a subject: %+v, %v", got, err)
	}
	// With no subject there is nothing to call it.
	if _, err := read(t, `{"paymentId":"p-1"}`, nil); !errors.Is(err, ErrUnknown) {
		t.Errorf("a bare object with no subject: %v", err)
	}
}

// A message that was a CloudEvent keeps it whole, for a contract that
// describes more than its data; one that was not has none.
func TestReadKeepsTheCloudEvent(t *testing.T) {
	const inner = `{"specversion":"1.0","id":"e-1","type":"beer.created","source":"/beers","traceparent":"00-ab","data":{"name":"Citra"}}`
	cases := map[string]struct {
		body  string
		attrs map[string]string
		want  string
	}{
		"structured":             {" " + inner + "\n", nil, inner},
		"inside EventBridge":     {`{"id":"outer","detail-type":"beer.created","source":"bus","detail":` + inner + `}`, nil, inner},
		"binary":                 {`{"name":"Citra"}`, map[string]string{"ce-specversion": "1.0", "ce-id": "e-1", "ce-type": "beer.created", "ce-traceparent": "00-ab", "content-type": "application/json", "x-other": "no"}, `{"data":{"name":"Citra"},"datacontenttype":"application/json","id":"e-1","specversion":"1.0","traceparent":"00-ab","type":"beer.created"}`},
		"an EventBridge event":   {`{"id":"e-1","detail-type":"beer.created","source":"bus","detail":{"name":"Citra"}}`, nil, ""},
		"a message on a subject": {`{"name":"Citra"}`, map[string]string{broker.AttrSubject: "beer.created"}, ""},
	}
	for name, c := range cases {
		got, err := read(t, c.body, c.attrs)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(got.CloudEvent) != c.want {
			t.Errorf("%s: CloudEvent = %s, want %s", name, got.CloudEvent, c.want)
		}
	}
}
