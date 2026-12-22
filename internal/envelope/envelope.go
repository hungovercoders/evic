// Package envelope reads a bus message as an event. Whatever carried it,
// a CloudEvent, a raw EventBridge event or a message with no envelope on
// a subject, the payload ends up in Data and the name of what happened
// in Type, so one filter fits them all.
package envelope

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/hungovercoders/evic/internal/broker"
)

// Event is a message with its envelope read.
type Event struct {
	ID     string
	Type   string
	Source string
	// Time is RFC 3339 in UTC: the event's own time when it carries a
	// readable one, otherwise when evic received it.
	Time string
	// Data is the payload as JSON; "null" when the event has none.
	Data json.RawMessage
	// CloudEvent is the CloudEvent the message was, as a JSON object:
	// as it was sent in structured mode, and put together from its
	// headers and its body in binary mode. Nil for a message that was
	// not one. It is what a contract that describes the whole CloudEvent
	// is held against, and is not kept once that is done.
	CloudEvent json.RawMessage
}

// ErrUnknown reports a message that is neither a CloudEvent nor an
// EventBridge event.
var ErrUnknown = errors.New("not a CloudEvent (no specversion) or an EventBridge event (no detail-type and detail)")

// Read interprets a message. The event's ID may be empty: not every
// envelope requires one.
func Read(m broker.Message) (Event, error) {
	if ce(m, "specversion") != "" {
		ev := binaryCloudEvent(m)
		if ev.Type == "" {
			return Event{}, errors.New("the event has no type")
		}
		return ev, nil
	}
	var fields map[string]json.RawMessage
	notObject := decode(m.Body, &fields) != nil
	var ev Event
	switch {
	case fields["specversion"] != nil:
		ev = cloudEvent(fields)
		ev.CloudEvent = bytes.TrimSpace(m.Body)
	case fields["detail-type"] != nil && fields["detail"] != nil:
		ev = eventBridge(fields)
	case m.Attributes[broker.AttrSubject] != "":
		ev = bare(m)
	case notObject:
		return Event{}, errors.New("not a JSON object")
	default:
		return Event{}, ErrUnknown
	}
	if ev.Type == "" {
		return Event{}, errors.New("the event has no type")
	}
	ev.Time = normaliseTime(ev.Time, m.Received)
	return ev, nil
}

func cloudEvent(f map[string]json.RawMessage) Event {
	ev := Event{ID: text(f["id"]), Type: text(f["type"]), Source: text(f["source"]), Time: text(f["time"])}
	switch {
	case f["data"] != nil:
		ev.Data = f["data"]
	case f["data_base64"] != nil:
		ev.Data = f["data_base64"]
	default:
		ev.Data = json.RawMessage("null")
	}
	return ev
}

// eventBridge reads the envelope EventBridge delivers to a target. A
// CloudEvent carried in detail is unwrapped, with the outer envelope
// filling whatever it leaves out.
func eventBridge(f map[string]json.RawMessage) Event {
	outer := Event{ID: text(f["id"]), Type: text(f["detail-type"]), Source: text(f["source"]), Time: text(f["time"]), Data: f["detail"]}
	var detail map[string]json.RawMessage
	if decode(f["detail"], &detail) != nil || detail["specversion"] == nil {
		return outer
	}
	inner := cloudEvent(detail)
	inner.CloudEvent = f["detail"]
	if inner.ID == "" {
		inner.ID = outer.ID
	}
	if inner.Type == "" {
		inner.Type = outer.Type
	}
	if inner.Source == "" {
		inner.Source = outer.Source
	}
	if inner.Time == "" {
		inner.Time = outer.Time
	}
	return inner
}

func binaryCloudEvent(m broker.Message) Event {
	ev := Event{ID: ce(m, "id"), Type: ce(m, "type"), Source: ce(m, "source"), Time: normaliseTime(ce(m, "time"), m.Received), Data: payload(m.Body)}
	ev.CloudEvent = structured(m, ev.Data)
	return ev
}

// cePrefixes are what a binary-mode CloudEvent's attributes are carried
// under: ce-<name> over HTTP and NATS, ce_<name> on Kafka, and
// cloudEvents:<name> or cloudEvents_<name> over AMQP, which RabbitMQ
// hands on as headers. Adapters lower-case header names.
var cePrefixes = []string{"ce-", "ce_", "cloudevents:", "cloudevents_"}

// structured is a binary-mode CloudEvent as the object it would be in
// structured mode: each attribute its headers carry, as the string a
// header is, its content type and its data.
func structured(m broker.Message, data json.RawMessage) json.RawMessage {
	event := map[string]any{"data": data}
	for name, value := range m.Attributes {
		for _, prefix := range cePrefixes {
			if attribute, ok := strings.CutPrefix(name, prefix); ok && attribute != "" && value != "" {
				event[attribute] = value
			}
		}
	}
	if contentType := m.Attributes["content-type"]; contentType != "" {
		event["datacontenttype"] = contentType
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return nil
	}
	return raw
}

// ce reads an attribute of a binary-mode CloudEvent from the headers
// that carry it.
func ce(m broker.Message, name string) string {
	for _, prefix := range cePrefixes {
		if v := m.Attributes[prefix+name]; v != "" {
			return v
		}
	}
	return ""
}

// bare reads a message that carries no envelope, on a bus that says
// where it was published: the subject is the only name it has, so that
// is its type, and the whole body is its payload.
func bare(m broker.Message) Event {
	return Event{Type: m.Attributes[broker.AttrSubject], Data: payload(m.Body)}
}

// payload is a body as JSON: itself when it is JSON, a string when it
// is not, and null when there is none.
func payload(body []byte) json.RawMessage {
	body = bytes.TrimSpace(body)
	switch {
	case len(body) == 0:
		return json.RawMessage("null")
	case json.Valid(body):
		return body
	}
	text, _ := json.Marshal(string(body))
	return text
}

func decode(raw []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(into)
}

// text reads a JSON string; anything else is no value.
func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func normaliseTime(s string, fallback time.Time) string {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return fallback.UTC().Format(time.RFC3339Nano)
}
