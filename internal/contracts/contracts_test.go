package contracts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func load(t *testing.T) *Set {
	t.Helper()
	set, err := Load("testdata")
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestLoadFindsMessagesByName(t *testing.T) {
	// PaymentSettled is reached through a channel's $ref and through
	// components: once. OrderPlaced takes its name from the message, not
	// its key; OrderNoted has no payload, so nothing to check.
	want := []string{"OrderPlaced", "PaymentCancelled", "PaymentSettled"}
	if got := load(t).Types(); !reflect.DeepEqual(got, want) {
		t.Errorf("Types() = %v, want %v", got, want)
	}
}

func TestValidate(t *testing.T) {
	set := load(t)
	cases := []struct {
		name, typ, data string
		valid           bool
		path, message   string
	}{
		{"a valid payload", "PaymentSettled", `{"paymentId":"p-1a","amount":10.5,"currency":"GBP"}`, true, "", ""},
		{"a missing property", "PaymentSettled", `{"paymentId":"p-1a","amount":10.5}`, false, "data", "currency"},
		{"a wrong type", "PaymentSettled", `{"paymentId":"p-1a","amount":"ten","currency":"GBP"}`, false, "data.amount", "type"},
		{"a broken rule", "PaymentSettled", `{"paymentId":"p-1a","amount":0,"currency":"GBP"}`, false, "data.amount", "exclusiveMinimum"},
		{"a payload that is not an object", "PaymentSettled", `"p-1a"`, false, "data", "type"},
		{"a multi-format payload", "OrderPlaced", `{"orderId":"o-1","lines":[{"sku":"a","qty":2}]}`, true, "", ""},
		{"inside an array, through a $ref", "OrderPlaced", `{"orderId":"o-1","lines":[{"sku":"a"},{"qty":2}]}`, false, "data.lines[]", "sku"},
		{"a schema that refers to itself", "OrderPlaced", `{"orderId":"o-1","lines":[{"sku":"a"}],"parent":{"child":{"child":{"depth":"deep"}}}}`, false, "data.parent.child.child.depth", "type"},
	}
	for _, c := range cases {
		valid, problems := set.Validate(c.typ, json.RawMessage(c.data))
		if valid == nil {
			t.Errorf("%s: no verdict", c.name)
			continue
		}
		if *valid != c.valid {
			t.Errorf("%s: valid = %v (%v), want %v", c.name, *valid, problems, c.valid)
			continue
		}
		if c.valid {
			if len(problems) != 0 {
				t.Errorf("%s: valid with problems %v", c.name, problems)
			}
			continue
		}
		if len(problems) != 1 || problems[0].Path != c.path || !strings.Contains(problems[0].Message, c.message) {
			t.Errorf("%s: problems = %+v, want path %q and a message containing %q", c.name, problems, c.path, c.message)
		}
	}
}

func TestValidateWithoutAContract(t *testing.T) {
	if valid, problems := load(t).Validate("Unknown", json.RawMessage(`{}`)); valid != nil || problems != nil {
		t.Errorf("an uncovered type got a verdict: %v %v", *valid, problems)
	}
	if valid, _ := load(t).Validate("OrderNoted", json.RawMessage(`{}`)); valid != nil {
		t.Error("a message with no payload got a verdict")
	}
	var none *Set
	if valid, _ := none.Validate("PaymentSettled", json.RawMessage(`{}`)); valid != nil {
		t.Error("a nil set gave a verdict")
	}
	if none.Types() != nil {
		t.Error("a nil set has types")
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]struct{ doc, want string }{
		"asyncapi 2":        {`{"asyncapi":"2.6.0"}`, "evic reads AsyncAPI 3"},
		"no messages":       {`{"asyncapi":"3.0.0"}`, "holds no AsyncAPI 3 message"},
		"a dangling ref":    {`{"asyncapi":"3.0.0","components":{"messages":{"A":{"payload":{"$ref":"#/components/schemas/Gone"}}}}}`, "points at nothing"},
		"a ref to a file":   {`{"asyncapi":"3.0.0","components":{"messages":{"A":{"payload":{"$ref":"./a.json"}}}}}`, "there is no such file"},
		"a ref to a URL":    {`{"asyncapi":"3.0.0","components":{"messages":{"A":{"payload":{"$ref":"https://example.com/a.json"}}}}}`, "only references within the document (#/...) or to a file beside it"},
		"an avro payload":   {`{"asyncapi":"3.0.0","components":{"messages":{"A":{"payload":{"schemaFormat":"application/vnd.apache.avro;version=1.9.0","schema":{}}}}}}`, "is not supported"},
		"a circular ref":    {`{"asyncapi":"3.0.0","components":{"messages":{"A":{"$ref":"#/components/messages/A"}}}}`, "circle"},
		"a duplicate name":  {`{"asyncapi":"3.0.0","components":{"messages":{"A":{"name":"X","payload":{}},"B":{"name":"X","payload":{}}}}}`, "defined twice"},
		"a broken document": {`{"asyncapi":`, "yaml"},
	}
	for name, c := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "doc.json"), []byte(c.doc), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, c.want)
		}
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a missing directory loaded")
	}
}
