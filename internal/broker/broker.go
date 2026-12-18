// Package broker is the seam between evic and the buses it listens on.
// An adapter only moves bytes: what a message means is the envelope
// package's business, so every adapter shares one reading of CloudEvents
// and EventBridge events.
package broker

import (
	"context"
	"net"
	"strings"
	"time"
)

// Message is what a bus delivered, before evic interprets it.
type Message struct {
	// Body is the message as the bus carried it.
	Body []byte
	// Attributes are the bus's own headers, lower-cased: the ce-* headers
	// of a binary-mode CloudEvent, Kafka headers, SNS message attributes.
	Attributes map[string]string
	// Received is when the adapter took delivery.
	Received time.Time
}

// AttrSubject is the attribute an adapter sets to where on the bus a
// message was published, when the bus has such a thing: a NATS subject.
// It is the bus's own addressing, not part of the message, and the
// envelope package uses it to name a message that carries no envelope.
// No header can collide with it: adapters set it after copying headers.
const AttrSubject = "evic-subject"

// Adapter listens on one bus.
type Adapter interface {
	// Name identifies the adapter in /v1/health and the logs.
	Name() string
	// Open creates whatever the adapter needs to listen, temporary
	// resources included, and returns once events published from now on
	// will be caught.
	Open(ctx context.Context) error
	// Receive blocks until messages arrive or ctx ends. It returns
	// ctx.Err() when ctx ends, and any other error is the end of this
	// adapter: the run ends, or with --reconnect another is opened.
	Receive(ctx context.Context) ([]Message, error)
	// Close removes everything Open created. It is idempotent and takes
	// its own context, because the run's context is already cancelled
	// when Ctrl-C arrives.
	Close(ctx context.Context) error
}

// Cautioner is an adapter that may have something to say before it
// listens: a way it was asked to connect that the user may not have
// meant. The caution is one sentence, or "" when there is none.
type Cautioner interface {
	Caution() string
}

// Exposed reports whether what is sent to any of the hosts without TLS
// could be read on the way: that is, whether one of them is another
// machine. Each host may carry a port.
func Exposed(hosts ...string) bool {
	for _, host := range hosts {
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		host = strings.Trim(host, "[]")
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			continue
		}
		if strings.EqualFold(host, "localhost") {
			continue
		}
		return true
	}
	return false
}

// PlaintextCaution is the caution for credentials about to cross a
// network unencrypted, and how to encrypt them.
func PlaintextCaution(what, secure string) string {
	return what + " will cross the network unencrypted, readable by anyone on the way: use " + secure
}
