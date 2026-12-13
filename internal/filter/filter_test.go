package filter

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func subject(t *testing.T, data string) Subject {
	t.Helper()
	var v any
	dec := json.NewDecoder(bytes.NewReader([]byte(data)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return Subject{ID: "e-1", Type: "PaymentSettled", Source: "payments-api", Time: "2026-12-07T10:00:00Z", Data: v}
}

func TestMatch(t *testing.T) {
	s := subject(t, `{
		"paymentId": "p-1", "ref": "42", "amount": 10.50, "count": 3, "big": 9007199254740993,
		"live": true, "note": null, "empty": "", "at": "2026-12-07T10:00:00Z",
		"customer": {"name": "Jo Bloggs", "address": {"city": "Cardiff"}},
		"items": [{"sku": "a"}, {"sku": "b"}],
		"dotted.key": "x", "a:b": "colon", "arn": "arn:aws:events:eu-west-2:1:rule/x"
	}`)
	cases := []struct {
		where string
		want  bool
	}{
		{"data.paymentId:p-1", true},
		{"data.paymentId:p-2", false},
		{"detail.paymentId:p-1", true}, // the EventBridge name for data
		{"data.customer.address.city:Cardiff", true},
		{"data.customer.name:Jo Bloggs", true},
		{"data.items[0].sku:a", true},
		{"data.items[-1].sku:b", true},
		{"data.items[2].sku:a", false},
		{`data["dotted.key"]:x`, true},
		{`data["a:b"]:colon`, true},
		{"data.at:2026-12-07T10:00:00Z", true}, // the value keeps its colons
		{"data.arn:arn:aws:events:eu-west-2:1:rule/x", true},
		{"data.amount:10.5", true},
		{"data.amount:10.50", true},
		{"data.amount:1.05e1", true},
		{"data.amount:10.6", false},
		{"data.count:3", true},
		{"data.count:3.0", true},
		{"data.big:9007199254740993", true},
		{"data.big:9007199254740992", false}, // not rounded through float64
		{"data.ref:42", true},                // a string that looks like a number
		{`data.ref:"42"`, true},
		{`data.count:"3"`, false}, // quoted: only a string matches
		{"data.live:true", true},
		{"data.live:false", false},
		{`data.live:"true"`, false},
		{"data.note:null", true},
		{"data.empty:", true},
		{"data.paymentId:", false},
		{"data.missing:x", false},
		{"data.missing:null", false}, // absent is not null
		{"data.customer:Jo Bloggs", false},
		{"data.items:a", false},
		{"data.paymentId.deeper:p-1", false},
		{"type:PaymentSettled", true},
		{"source:payments-api", true},
		{"id:e-1", true},
		{"time:2026-12-07T10:00:00Z", true},
		{"type:paymentsettled", false},
	}
	for _, c := range cases {
		cond, err := Parse(c.where)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.where, err)
			continue
		}
		if got := cond.Match(s); got != c.want {
			t.Errorf("%q matched %v, want %v", c.where, got, c.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"":                     "expected <path>:<value>",
		"data.paymentId":       "no colon",
		"paymentId:p-1":        `unknown field "paymentId"`,
		"body.x:1":             `unknown field "body"`,
		"data..x:1":            "empty key",
		"data.:1":              "empty key",
		"data.items[x]:1":      "expected [<index>]",
		"data.items[0:1":       "expected [<index>]",
		"data.items[0]x:1":     "expected ., [ or :",
		`data["a"]x:1`:         "expected ., [ or :",
		`data["open:1`:         "unfinished quoted key",
		"type.name:x":          "plain value",
		`data.x:"unfinished\"`: "not a JSON string",
	}
	for where, want := range cases {
		_, err := Parse(where)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) = %v, want an error containing %q", where, err, want)
		}
	}
}

func TestField(t *testing.T) {
	c, err := Parse(`detail.items[-1]["a.b"].sku:x`)
	if err != nil {
		t.Fatal(err)
	}
	root, steps := c.Field()
	want := []Step{{Key: "items"}, {Index: -1, IsIndex: true}, {Key: "a.b"}, {Key: "sku"}}
	if root != "data" || len(steps) != len(want) {
		t.Fatalf("Field() = %q %v", root, steps)
	}
	for i := range want {
		if steps[i] != want[i] {
			t.Errorf("step %d = %+v, want %+v", i, steps[i], want[i])
		}
	}
	if c, _ := Parse("type:PaymentSettled"); true {
		if root, steps := c.Field(); root != "type" || len(steps) != 0 {
			t.Errorf("Field() = %q %v", root, steps)
		}
	}
}
