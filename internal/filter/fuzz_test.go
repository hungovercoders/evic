package filter

import (
	"bytes"
	"encoding/json"
	"testing"
)

func FuzzParseAndMatch(f *testing.F) {
	f.Add(`data.paymentId:p-1`, `{"paymentId":"p-1"}`)
	f.Add(`data.items[0].sku:"a b"`, `{"items":[{"sku":"a b"}]}`)
	f.Add(`data.n:1.0`, `{"n":1}`)
	f.Add(`type:PaymentSettled`, `null`)
	f.Fuzz(func(_ *testing.T, cond, data string) {
		c, err := Parse(cond)
		if err != nil {
			return
		}
		var decoded any
		dec := json.NewDecoder(bytes.NewReader([]byte(data)))
		dec.UseNumber()
		_ = dec.Decode(&decoded)
		c.Match(Subject{ID: "e-1", Type: "PaymentSettled", Source: "s", Time: "t", Data: decoded})
	})
}
