package contracts

import (
	"encoding/json"
	"path/filepath"
	"regexp"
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

// A pattern is followed where it can be written out. uniqueItems is
// not, and Validate says so: the caller is told rather than publishing
// something that looks like a good event.
func TestExampleFollowsAPatternAndNotUniqueItems(t *testing.T) {
	set := mockSet(t)
	data, ok := set.Example("OrderTagged", 0)
	if !ok || string(data) != `{"labels":["string","string"],"tag":"t-0"}` {
		t.Fatalf("got %s %v", data, ok)
	}
	valid, problems := set.Validate("OrderTagged", data)
	if valid == nil || *valid || len(problems) != 1 || problems[0].Path != "data.labels" {
		t.Errorf("a payload that repeats an item where none may: %v", problems)
	}
}

func TestMatchingWritesOutAPattern(t *testing.T) {
	for pattern, want := range map[string]string{
		"^[0-9a-f]{2}-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$": "aa-" + strings.Repeat("a", 32) + "-" + strings.Repeat("a", 16) + "-aa",
		"^t-[0-9]+$":         "t-0",
		"^(GB|FR)[0-9]{2}$":  "GB00",
		`^\d{4}-\d{2}$`:      "0000-00",
		`^[^/]+/v[1-9]\.x?$`: "a/v1.",
		"colou?r":            "color",
		"^[A-Z]{3}$":         "AAA",
	} {
		got, ok := matching(pattern)
		if !ok || got != want || !regexp.MustCompile(pattern).MatchString(got) {
			t.Errorf("matching(%q) = %q %v, want %q", pattern, got, ok, want)
		}
	}
	for _, pattern := range []string{"^(?=a)a$", "^a{2000}$", `^(a)\1$`} {
		if got, ok := matching(pattern); ok {
			t.Errorf("matching(%q) = %q, want none", pattern, got)
		}
	}
	// A string is left as it was built when the pattern cannot be met
	// within its length, or is already met by its format.
	for want, schema := range map[string]map[string]any{
		"str":        {"type": "string", "pattern": "^[a-z]{5}$", "maxLength": 3},
		"2026-01-01": {"type": "string", "format": "date", "pattern": "^[0-9-]+$"},
		"aaaaa":      {"type": "string", "pattern": "^[a-z]{5}$"},
	} {
		if got := text(schema); got != want {
			t.Errorf("text(%v) = %q, want %q", schema, got, want)
		}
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

// built is what the builder makes of a schema written as JSON.
func built(t *testing.T, schema string) string {
	t.Helper()
	var node map[string]any
	if err := json.Unmarshal([]byte(schema), &node); err != nil {
		t.Fatal(err)
	}
	defs, _ := node["$defs"].(map[string]any)
	out, err := json.Marshal(builder{defs: defs, within: map[string]bool{}, built: new(int)}.build(node, depth))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// The shapes a contract is likely to hold that a careless builder gets
// wrong: each of these once built a payload its own schema refused.
func TestExampleHoldsToTheSchema(t *testing.T) {
	for name, c := range map[string]struct{ schema, want string }{
		"a required name in one branch of allOf keeps the type another gives it": {
			`{"allOf":[{"$ref":"#/$defs/Base"},{"type":"object","required":["count"]}],
			  "$defs":{"Base":{"type":"object","properties":{"count":{"type":"integer"}}}}}`,
			`{"count":1}`,
		},
		"a required name nothing describes gets a placeholder": {
			`{"allOf":[{"type":"object","required":["id"]},{"type":"object","properties":{"n":{"type":"integer"}}}]}`,
			`{"id":"string","n":1}`,
		},
		"a chain of references is followed to its end": {
			`{"$ref":"#/$defs/Order","$defs":{
			  "Order":{"type":"object","properties":{"customer":{"$ref":"#/$defs/Customer"}}},
			  "Customer":{"type":"object","properties":{"address":{"$ref":"#/$defs/Address"}}},
			  "Address":{"type":"object","required":["country"],"properties":{"country":{"$ref":"#/$defs/Country"}}},
			  "Country":{"type":"string","enum":["GB","FR"]}}}`,
			`{"customer":{"address":{"country":"GB"}}}`,
		},
		"references that go round in a circle end": {
			`{"$ref":"#/$defs/A","$defs":{"A":{"$ref":"#/$defs/B"},"B":{"$ref":"#/$defs/A"}}}`,
			`null`,
		},
		"an object with a choice keeps its own properties": {
			`{"type":"object","required":["id"],"properties":{"id":{"type":"integer"}},
			  "oneOf":[{"required":["card"],"properties":{"card":{"type":"string"}}},{"required":["iban"],"properties":{"iban":{"type":"string"}}}]}`,
			`{"card":"string","id":1}`,
		},
		"a range narrower than one":    {`{"type":"number","exclusiveMinimum":0,"exclusiveMaximum":1}`, `0.5`},
		"a range between two integers": {`{"type":"number","exclusiveMinimum":5,"exclusiveMaximum":6}`, `5.5`},
		"an array that must be empty":  {`{"type":"array","maxItems":0,"items":{"type":"string"}}`, `[]`},
	} {
		if got := built(t, c.schema); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}
