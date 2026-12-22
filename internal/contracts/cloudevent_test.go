package contracts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The shape a contract takes when its events are CloudEvents: the
// envelope's attributes are kept in a file of their own, each message
// is named after what happened, and its payload is the whole CloudEvent
// with the type fixed.
const (
	envelopeYAML = `CloudEvent:
  type: object
  required: [specversion, id, source, type, time]
  properties:
    specversion: {const: "1.0"}
    id: {type: string, minLength: 1}
    source: {type: string}
    type: {type: string}
    time: {type: string, format: date-time}
    traceparent: {$ref: "#/Trace"}
Trace:
  type: string
  pattern: "^[0-9a-f]{2}-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$"
`
	beersYAML = `asyncapi: 3.0.0
info: {title: Beers, version: 0.1.0}
channels:
  beers:
    address: beers
    messages:
      beer_created_v1: {$ref: "#/components/messages/beer_created_v1"}
      beer_retired_v1: {$ref: "#/components/messages/beer_retired_v1"}
components:
  messages:
    beer_created_v1:
      name: beer_created_v1
      contentType: application/cloudevents+json
      payload:
        allOf:
          - $ref: ../../tools/asyncapi/cloudevent.yaml#/CloudEvent
          - type: object
            required: [data]
            properties:
              type: {const: com.example.beer.created.v1}
              data: {$ref: "#/components/schemas/Beer"}
    beer_retired_v1:
      payload:
        allOf:
          - $ref: ../../tools/asyncapi/cloudevent.yaml#/CloudEvent
          - type: object
            properties:
              type: {enum: [com.example.beer.retired.v1]}
  schemas:
    Beer:
      type: object
      required: [name, abv]
      properties:
        name: {type: string}
        abv: {type: number, minimum: 0}
`
	created = "com.example.beer.created.v1"
	retired = "com.example.beer.retired.v1"
)

// tree writes files beneath a new directory, which is a repository
// when repo is set, and returns it.
func tree(t *testing.T, repo bool, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if repo {
		files[".git/HEAD"] = "ref: refs/heads/main\n"
	}
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func beers(t *testing.T) *Set {
	t.Helper()
	root := tree(t, true, map[string]string{
		"specs/contracts/asyncapi.v0.yaml": beersYAML,
		"tools/asyncapi/cloudevent.yaml":   envelopeYAML,
	})
	set, err := Load(filepath.Join(root, "specs", "contracts"))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func event(typ, data, more string) json.RawMessage {
	return json.RawMessage(`{"specversion":"1.0","id":"e-1","source":"/beers","type":"` + typ + `","time":"2026-01-01T00:00:00Z"` + more + `,"data":` + data + `}`)
}

// A message whose payload describes a CloudEvent is listed by the type
// it fixes, with a constant or an enum of one, and not by its name.
func TestAMessageIsFoundByTheCloudEventTypeItFixes(t *testing.T) {
	set := beers(t)
	if got, want := set.Types(), []string{created, retired}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Types() = %v, want %v", got, want)
	}
	for _, typ := range []string{created, retired, "beer_created_v1"} {
		if !set.Knows(typ) {
			t.Errorf("the set does not know %s", typ)
		}
	}
}

func TestACloudEventIsHeldToItsMessage(t *testing.T) {
	set := beers(t)
	const good = `{"name":"Citra","abv":5.2}`
	cases := []struct {
		name, typ, data, more string
		bare                  bool // no CloudEvent came with the data
		valid                 bool
		path, message         string
	}{
		{"a CloudEvent as the contract has it", created, good, "", false, true, "", ""},
		{"with a trace", created, good, `,"traceparent":"00-` + strings.Repeat("a", 32) + `-` + strings.Repeat("b", 16) + `-01"`, false, true, "", ""},
		{"data of the wrong type", created, `{"name":"Citra","abv":"strong"}`, "", false, false, "data.abv", "type"},
		{"data missing a property", created, `{"name":"Citra"}`, "", false, false, "data", "abv"},
		{"an attribute that breaks its pattern", created, good, `,"traceparent":"nope"`, false, false, "traceparent", "pattern"},
		{"an attribute of the wrong type", created, good, `,"extra":1,"source":7`, false, false, "source", "type"},
		{"only the data, with no envelope to hold", created, good, "", true, true, "", ""},
		{"only the data, and wrong", created, `{"abv":-1,"name":"x"}`, "", true, false, "data.abv", "minimum"},
		{"a message that says nothing of data", retired, `{"anything":true}`, "", false, true, "", ""},
		{"and nothing of it bare", retired, `7`, "", true, true, "", ""},
	}
	for _, c := range cases {
		cloudEvent := event(c.typ, c.data, c.more)
		if c.bare {
			cloudEvent = nil
		}
		valid, problems := set.ValidateEvent(c.typ, json.RawMessage(c.data), cloudEvent)
		if valid == nil || *valid != c.valid {
			t.Errorf("%s: verdict %v (%v), want %v", c.name, valid, problems, c.valid)
			continue
		}
		if c.valid {
			continue
		}
		if len(problems) != 1 || problems[0].Path != c.path || !strings.Contains(problems[0].Message, c.message) {
			t.Errorf("%s: problems = %+v, want path %q and a message containing %q", c.name, problems, c.path, c.message)
		}
	}
	// An attribute the contract requires and the event lacks is a
	// problem with the event itself.
	lacking := json.RawMessage(`{"specversion":"1.0","source":"/beers","type":"` + created + `","time":"2026-01-01T00:00:00Z","data":` + good + `}`)
	if valid, problems := set.ValidateEvent(created, json.RawMessage(good), lacking); valid == nil || *valid || problems[0].Path != "" || !strings.Contains(problems[0].Message, `"id"`) {
		t.Errorf("an event with no id: %v", problems)
	}
}

// A payload that describes a CloudEvent is read as one whatever its
// message is named: one named after its type gets the verdict the event
// deserves, where its data alone could never satisfy the schema.
func TestAMessageNamedAfterItsTypeIsReadAsACloudEvent(t *testing.T) {
	const good = `{"name":"Citra","abv":5.2}`
	named := strings.ReplaceAll(beersYAML, "name: beer_created_v1", "name: "+created)
	root := tree(t, true, map[string]string{"specs/contracts/a.yaml": named, "tools/asyncapi/cloudevent.yaml": envelopeYAML})
	set, err := Load(filepath.Join(root, "specs", "contracts"))
	if err != nil {
		t.Fatal(err)
	}
	if valid, problems := set.ValidateEvent(created, json.RawMessage(good), event(created, good, "")); valid == nil || !*valid {
		t.Errorf("a good event of a message named after its type: %v", problems)
	}
	if valid, problems := set.ValidateEvent(created, json.RawMessage(`{"name":"Citra"}`), event(created, `{"name":"Citra"}`, "")); valid == nil || *valid || problems[0].Path != "data" {
		t.Errorf("an event lacking abv: %v", problems)
	}
	if valid, problems := set.Validate(created, json.RawMessage(good)); valid == nil || !*valid {
		t.Errorf("its data, come with no envelope: %v", problems)
	}

	// The message's own name is no type the schema allows.
	set = beers(t)
	if valid, _ := set.ValidateEvent("beer_created_v1", json.RawMessage(good), event("beer_created_v1", good, "")); valid == nil || *valid {
		t.Error("an event typed with the message's name passed a schema that fixes another type")
	}
}

// The content type alone does not make a payload a CloudEvent's: it is
// as often given beside a schema of the data, which is read as it was.
func TestACloudEventsContentTypeBesideADataSchema(t *testing.T) {
	set, err := Parse("a.yaml", []byte(`asyncapi: 3.0.0
info: {title: t, version: "1"}
defaultContentType: application/cloudevents+json
components:
  messages:
    BeerCreated:
      payload:
        type: object
        required: [name]
        properties:
          name: {type: string}
          type: {type: string}
`))
	if err != nil {
		t.Fatal(err)
	}
	whole := json.RawMessage(`{"specversion":"1.0","id":"1","source":"/s","type":"BeerCreated","data":{"name":"Citra"}}`)
	if valid, problems := set.ValidateEvent("BeerCreated", json.RawMessage(`{"name":"Citra"}`), whole); valid == nil || !*valid {
		t.Errorf("data against a data schema: %v", problems)
	}
	if valid, problems := set.ValidateEvent("BeerCreated", json.RawMessage(`{}`), whole); valid == nil || *valid || problems[0].Path != "data" {
		t.Errorf("data lacking name: %v", problems)
	}
	if _, ok := set.CloudEvent("BeerCreated", 0); ok {
		t.Error("a data schema gave a CloudEvent")
	}
}

// A type two messages fix is neither's: its events stay unchecked, and
// evic check says why.
func TestATypeTwoMessagesFixIsLeftUnchecked(t *testing.T) {
	twice := strings.ReplaceAll(beersYAML, "enum: [com.example.beer.retired.v1]", "const: "+created)
	root := tree(t, true, map[string]string{"specs/contracts/a.yaml": twice, "tools/asyncapi/cloudevent.yaml": envelopeYAML})
	dir := filepath.Join(root, "specs", "contracts")
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if valid, _ := set.Validate(created, json.RawMessage(`{}`)); valid != nil {
		t.Error("a type two messages fix got a verdict")
	}
	if got, want := set.Types(), []string{"beer_created_v1", "beer_retired_v1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Types() = %v, want %v", got, want)
	}
	_, _, findings, err := Lint(dir)
	if err != nil {
		t.Fatal(err)
	}
	said := false
	for _, f := range findings {
		said = said || (f.Rule == RuleAmbiguous && f.Severity == Warning && strings.Contains(f.Message, "beer_created_v1, beer_retired_v1 all fix"))
	}
	if !said {
		t.Errorf("findings: %+v", findings)
	}
}

// A payload that has a type property and does not describe a CloudEvent
// fixes nothing: data may have a field called type.
func TestDataWithATypePropertyIsNotACloudEvent(t *testing.T) {
	set, err := Parse("a.yaml", []byte(`asyncapi: 3.0.0
components:
  messages:
    Shipped:
      payload:
        type: object
        properties:
          type: {const: parcel.shipped}
    Described:
      payload:
        type: object
        required: [specversion]
        properties:
          type: {const: parcel.described}
    ByDefault:
      payload: {type: object, properties: {type: {const: parcel.defaulted}}}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := set.Types(), []string{"ByDefault", "Shipped", "parcel.described"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Types() = %v, want %v", got, want)
	}
	set, err = Parse("a.yaml", []byte("asyncapi: 3.0.0\ndefaultContentType: application/cloudevents+json; charset=utf-8\ncomponents:\n  messages:\n    ByDefault:\n      payload: {type: object, properties: {type: {const: parcel.defaulted}}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := set.Types(), []string{"parcel.defaulted"}; !reflect.DeepEqual(got, want) {
		t.Errorf("with a default content type: Types() = %v, want %v", got, want)
	}
}

// evic mock and evic check read the same messages: the example is the
// data, the CloudEvent is the whole of it, and a path is looked for in
// the data.
func TestACloudEventMessageBuildsAndDeclares(t *testing.T) {
	set := beers(t)
	data, ok := set.Example(created, 0)
	if !ok || string(data) != `{"abv":0,"name":"string"}` {
		t.Errorf("Example = %s %v", data, ok)
	}
	whole, ok := set.CloudEvent(created, 0)
	if !ok || whole["type"] != created || whole["specversion"] != "1.0" || whole["traceparent"] != "aa-"+strings.Repeat("a", 32)+"-"+strings.Repeat("a", 16)+"-aa" {
		t.Errorf("CloudEvent = %v %v", whole, ok)
	}
	raw, _ := json.Marshal(whole)
	if valid, problems := set.ValidateEvent(created, data, raw); valid == nil || !*valid {
		t.Errorf("the CloudEvent built for a message breaks it: %v", problems)
	}
	if answer, _ := set.Declares(created, []Step{{Key: "abv"}}); answer != Declared {
		t.Errorf("data.abv: %v", answer)
	}
	if answer, near := set.Declares(created, []Step{{Key: "strength"}}); answer != Undeclared || !reflect.DeepEqual(near, []string{"abv", "name"}) {
		t.Errorf("data.strength: %v %v", answer, near)
	}
}

// A reference to another file is followed inside the repository the
// contracts are in, or their own directory when they are in none.
func TestAReferenceToAFileIsConfined(t *testing.T) {
	files := func() map[string]string {
		return map[string]string{"specs/contracts/asyncapi.v0.yaml": beersYAML, "tools/asyncapi/cloudevent.yaml": envelopeYAML}
	}
	// In no repository, ../../tools is outside the contracts directory.
	root := tree(t, false, files())
	if _, err := Load(filepath.Join(root, "specs", "contracts")); err == nil || !strings.Contains(err.Error(), "is outside") || !strings.Contains(err.Error(), "as far as evic follows a reference") {
		t.Errorf("a reference out of the directory, in no repository: %v", err)
	}
	// A whole directory of them is fine: the file is inside it.
	if _, err := Load(root); err != nil {
		t.Errorf("a reference within the directory: %v", err)
	}
	// Out of the repository is refused, by a path or through a link.
	outside := tree(t, false, map[string]string{"secret.yaml": "CloudEvent: {type: object}\n"})
	for name, ref := range map[string]string{
		"a path":    filepath.ToSlash(filepath.Join(outside, "secret.yaml")) + "#/CloudEvent",
		"dots":      "../../../" + filepath.Base(outside) + "/secret.yaml#/CloudEvent",
		"a symlink": "./link.yaml#/CloudEvent",
	} {
		f := files()
		f["specs/contracts/asyncapi.v0.yaml"] = strings.ReplaceAll(beersYAML, "../../tools/asyncapi/cloudevent.yaml#/CloudEvent", ref)
		root := tree(t, true, f)
		if name == "a symlink" {
			if err := os.Symlink(filepath.Join(outside, "secret.yaml"), filepath.Join(root, "specs", "contracts", "link.yaml")); err != nil {
				t.Skip("no symlinks here")
			}
		}
		_, err := Load(filepath.Join(root, "specs", "contracts"))
		if err == nil || !strings.Contains(err.Error(), "is outside") {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "type: object") {
			t.Errorf("%s: the error quotes the file: %v", name, err)
		}
	}
	// A document in memory has no directory to read from.
	if _, err := Parse("a.yaml", []byte(beersYAML)); err == nil || !strings.Contains(err.Error(), "can refer only within itself") {
		t.Errorf("a document in memory: %v", err)
	}
}

// What a file refers to is read from where that file is, and a message
// may itself be kept in another file.
func TestReferencesGoOnFromTheFileTheyAreIn(t *testing.T) {
	root := tree(t, true, map[string]string{
		"contracts/a.yaml": `asyncapi: 3.0.0
channels:
  parcels:
    messages:
      shipped: {$ref: "../shared/messages.yaml#/ParcelShipped"}
`,
		"shared/messages.yaml": `ParcelShipped:
  payload:
    type: object
    required: [parcel]
    properties:
      parcel: {$ref: "schemas/parcel.json"}
`,
		"shared/schemas/parcel.json": `{"type":"object","required":["weight"],"properties":{"weight":{"type":"number"},"inside":{"$ref":"#"}}}`,
	})
	set, err := Load(filepath.Join(root, "contracts"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := set.Types(), []string{"ParcelShipped"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Types() = %v, want %v", got, want)
	}
	if valid, _ := set.Validate("ParcelShipped", json.RawMessage(`{"parcel":{"weight":2,"inside":{"weight":1}}}`)); valid == nil || !*valid {
		t.Error("a good parcel failed")
	}
	valid, problems := set.Validate("ParcelShipped", json.RawMessage(`{"parcel":{"weight":2,"inside":{"weight":"light"}}}`))
	if valid == nil || *valid || problems[0].Path != "data.parcel.inside.weight" {
		t.Errorf("a parcel inside a parcel: %v", problems)
	}
}

// A contracts directory holds other documents too. One that is YAML or
// JSON and not AsyncAPI is passed over without a word.
func TestOtherDocumentsAreSkipped(t *testing.T) {
	dir := tree(t, true, map[string]string{
		"asyncapi.yaml":   "asyncapi: 3.0.0\ncomponents:\n  messages:\n    A: {payload: {type: object}}\n",
		"openapi.json":    `{"openapi":"3.0.3","info":{"title":"Beers","version":"0"},"paths":{}}`,
		"beers.odcs.yaml": "apiVersion: v3.0.2\nkind: DataContract\nid: beers\nschema:\n  - name: beers\n",
		"fixtures.json":   `[{"name":"Citra"}]`,
		"empty.yaml":      "",
		"scalar.yml":      "just words\n",
	})
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := set.Types(); !reflect.DeepEqual(got, []string{"A"}) {
		t.Errorf("Types() = %v", got)
	}
	_, documents, findings, err := Lint(dir)
	if err != nil || documents != 1 || len(findings) != 0 {
		t.Errorf("Lint: %d documents, %+v, %v", documents, findings, err)
	}
}
