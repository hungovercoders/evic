package contracts

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func mockSet(t *testing.T) *Set {
	t.Helper()
	set, err := Load("testmock")
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// A payload built from a schema holds to it: types, what is required,
// enums, constants, defaults, formats, bounds and a schema inside itself.
func TestExampleIsBuiltFromTheSchema(t *testing.T) {
	set := mockSet(t)
	data, ok := set.Example("OrderPlaced", 0)
	if !ok {
		t.Fatal("no example for OrderPlaced")
	}
	if valid, problems := set.Validate("OrderPlaced", data); valid == nil || !*valid {
		t.Fatalf("the built payload breaks its own contract: %v\n%s", problems, data)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]any{
		"orderId": "00000000-0000-4000-8000-000000000000", "status": "placed", "channel": "web", "currency": "GBP",
		"total": 0.5, "quantity": 4.0, "code": "stringxx", "short": "str", "placedAt": "2026-01-01T00:00:00Z", "gift": true, "note": "string",
	} {
		if got[field] != want {
			t.Errorf("%s = %v, want %v", field, got[field], want)
		}
	}
	if lines, _ := got["lines"].([]any); len(lines) != 2 || lines[0].(map[string]any)["sku"] != "A1" {
		t.Errorf("lines = %v, want two with the schema's example sku", got["lines"])
	}
	customer, _ := got["customer"].(map[string]any)
	if contact, _ := customer["contact"].(map[string]any); contact["email"] != "someone@example.com" {
		t.Errorf("customer.contact = %v, want the first of oneOf", customer["contact"])
	}
	// The customer who referred this one is a customer too, and so on:
	// it stops, and what is left is still valid.
	if strings.Count(string(data), `"referredBy"`) < 1 || strings.Count(string(data), `"referredBy"`) > depth {
		t.Errorf("a schema inside itself was followed %d times", strings.Count(string(data), `"referredBy"`))
	}
	// The same question has the same answer.
	if again, _ := set.Example("OrderPlaced", 7); string(again) != string(data) {
		t.Errorf("a second build differs:\n%s\n%s", data, again)
	}
}

// A message's own examples are used before anything is built, in turn.
func TestExampleUsesTheMessagesExamples(t *testing.T) {
	set := mockSet(t)
	for n, want := range []string{`{"carrier":"Royal Mail","orderId":"o-1"}`, `{"carrier":"DPD","orderId":"o-2"}`, `{"carrier":"Royal Mail","orderId":"o-1"}`} {
		if got, _ := set.Example("OrderShipped", n); string(got) != want {
			t.Errorf("example %d = %s, want %s", n, got, want)
		}
	}
}

// A pattern is not followed, and Validate says so: the caller is told
// rather than publishing something that looks like a good event.
func TestExampleDoesNotFollowAPattern(t *testing.T) {
	set := mockSet(t)
	data, ok := set.Example("OrderTagged", 0)
	if !ok || string(data) != `{"tag":"string"}` {
		t.Fatalf("got %s %v", data, ok)
	}
	if valid, _ := set.Validate("OrderTagged", data); valid == nil || *valid {
		t.Error("a payload that breaks its pattern was called valid")
	}
}

func TestExampleOfNothing(t *testing.T) {
	if _, ok := mockSet(t).Example("NoSuchEvent", 0); ok {
		t.Error("an example for a type no contract covers")
	}
	var none *Set
	if _, ok := none.Example("OrderPlaced", 0); ok {
		t.Error("an example from no contracts at all")
	}
	// Every message of the documents evic's own tests use can be built.
	set, err := Load(filepath.Join("testdata"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range set.Types() {
		if _, ok := set.Example(name, 0); !ok {
			t.Errorf("no example for %s", name)
		}
	}
}
