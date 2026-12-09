// Package demo is the made-up payments service behind evic demo: its
// AsyncAPI contract, and a publisher that delivers its events to a
// running evic over HTTP, as a real service would. Nothing here needs a
// network beyond the machine it runs on.
package demo

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/hungovercoders/evic/internal/contracts"
)

// Source is who the demo's events say they are from.
const Source = "demo-payments"

//go:embed payments.yaml
var contract []byte

// Contracts is the demo's AsyncAPI document, read as --contracts reads
// one from a directory.
func Contracts() (*contracts.Set, error) {
	return contracts.Parse("demo/payments.yaml", contract)
}

// steps is the story the publisher tells, over and over: two payments,
// the second of which is published with its amount as text, which
// breaks its contract, and a receipt no contract covers. It never
// publishes a PaymentFailed, so asking that none turns up is answered
// yes.
const steps = 6

// Event is the nth event of the story, as a structured CloudEvent. The
// same n always gives the same event but for its time.
func Event(n int, now time.Time) []byte {
	round := n / steps
	first, second := fmt.Sprintf("p-%x", 0x1000+2*round), fmt.Sprintf("p-%x", 0x1001+2*round)
	amount := float64(1250+round*375%9000) / 100
	var kind string
	var data map[string]any
	switch n % steps {
	case 0:
		kind, data = "PaymentRequested", map[string]any{"paymentId": first, "amount": amount, "currency": "GBP"}
	case 1:
		kind, data = "PaymentSettled", map[string]any{"paymentId": first, "amount": amount, "currency": "GBP"}
	case 2:
		kind, data = "ReceiptEmailed", map[string]any{"paymentId": first, "to": "customer@example.com"}
	case 3:
		kind, data = "PaymentRequested", map[string]any{"paymentId": second, "amount": 42.0, "currency": "EUR"}
	case 4:
		kind, data = "PaymentSettled", map[string]any{"paymentId": second, "amount": "42.00", "currency": "EUR"}
	default:
		kind, data = "PaymentRefunded", map[string]any{"paymentId": first, "reason": "the customer asked"}
	}
	raw, _ := json.Marshal(map[string]any{
		"specversion": "1.0", "id": fmt.Sprintf("demo-%d", n+1), "type": kind, "source": Source,
		"time": now.UTC().Format(time.RFC3339), "data": data,
	})
	return raw
}

// Publish delivers the story to the evic at url, one event every
// interval, until ctx ends. A delivery that fails is not retried: the
// evic it talks to is the one it runs inside, and that only stops
// answering when the demo is over.
func Publish(ctx context.Context, url string, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for n := 0; ; n++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/v1/ingest", bytes.NewReader(Event(n, time.Now())))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/cloudevents+json")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
