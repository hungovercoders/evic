// Command schemas writes the JSON Schemas of what evic reads and writes
// over HTTP and on its streams into website/public/schemas/, which the
// site serves at evic.sh/schemas/, so a client can validate an answer or
// generate types from it. They are built by reflecting over the server's
// own response types, so a field cannot be added there without appearing
// here, and the generator fails when a field has no description below.
// Run it with `task schemas`; TestSchemasAreCurrent fails when they are
// stale.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/hungovercoders/evic/internal/mock"
	"github.com/hungovercoders/evic/internal/server"
	"github.com/hungovercoders/evic/scripts/internal/gen"
)

const (
	draft = "https://json-schema.org/draft/2020-12/schema"
	// Dir holds the schemas, and BaseURL is where they are published:
	// each schema's $id.
	Dir     = "website/public/schemas"
	BaseURL = "https://evic.sh/schemas/"
)

// titles names each schema, and descriptions documents every property by
// its dotted path within it.
var titles = map[string]string{
	"events":         "The answer to GET /v1/events and POST /v1/events/search",
	"event":          "One event: an element of events, a line of evic tail, a line of evic serve --json's log",
	"error":          "The answer to a request the HTTP API refused",
	"health":         "The answer to GET /v1/health",
	"search":         "The body of POST /v1/events/search",
	"cli-error":      "The object a command writes to stderr with --json when it fails",
	"mock":           "The body of POST /v1/mock (evic mock)",
	"mock-published": "The answer to POST /v1/mock (evic mock)",
	"mock-types":     "The answer to GET /v1/mock (evic mock)",
}

var descriptions = map[string]string{
	"events.count":                        "How many events matched: the length of events.",
	"events.cursor":                       "Pass it as since to see only what is heard after this answer. Opaque.",
	"events.events":                       "The matches, oldest first; empty when nothing matched.",
	"events.absent":                       "Present only when the request asked for an absent window.",
	"events.absent.window":                "The window as evic read it, for example 3s.",
	"events.absent.held":                  "True exactly when count is 0: nothing matched within the window.",
	"events.gaps":                         "With --reconnect: the stretches evic was not listening in that the request reaches back over, oldest first. Left out when there are none.",
	"events.gaps.from":                    "When evic noticed its connection to the bus had ended. RFC 3339, UTC.",
	"events.gaps.to":                      "When it was listening again. Left out while it is still reconnecting.",
	"event.id":                            "The event's own id, or evic-<n> when its envelope had none.",
	"event.type":                          "What happened: a CloudEvent's type, an EventBridge event's detail-type.",
	"event.source":                        "Who said so.",
	"event.time":                          "RFC 3339, UTC: the event's own time, or when evic received it.",
	"event.data":                          "The payload, whatever envelope carried it; null when there is none.",
	"event.valid":                         "The payload against its AsyncAPI contract; null when no contract covers its type.",
	"event.errors":                        "Why valid is false; empty otherwise.",
	"event.errors.path":                   "Where in the event the problem is, for example data.amount.",
	"event.errors.message":                "What is wrong there.",
	"error.error":                         "Why the request was refused.",
	"error.error.code":                    "For a program: stable, for example bad-where.",
	"error.error.param":                   "The parameter at fault; left out when there is none.",
	"error.error.message":                 "For a person: may be reworded between releases.",
	"health.status":                       "ok once events published from now on will be caught; starting before that; reconnecting while a lost connection to the bus is being made again (with --reconnect).",
	"health.version":                      "evic's version.",
	"health.adapter":                      "What evic is listening with: webhook, eventbridge, sns, nats, kafka, rabbitmq or cloudflare.",
	"health.buffered":                     "How many events evic holds.",
	"search.type":                         "Only events of exactly this type.",
	"search.where":                        "Conditions as <path>:<value>; every one must hold.",
	"search.since":                        "A cursor from an earlier answer: only events heard after it.",
	"search.absent":                       "A window such as 3s, above zero and at most 5m.",
	"mock.type":                           "The event to publish: the name of a message in the contracts.",
	"mock.data":                           "An object laid over the example payload, key by key; left out, the example is published as it is.",
	"mock-published.event":                "The event that was published, as /v1/events will show it.",
	"mock-published.event.id":             "mock-<n>, counted from 1.",
	"mock-published.event.type":           "The message it was made from.",
	"mock-published.event.source":         "Who the mock says it is: --source.",
	"mock-published.event.time":           "When it was published. RFC 3339, UTC.",
	"mock-published.event.data":           "Its payload.",
	"mock-published.event.valid":          "The payload against its own contract.",
	"mock-published.event.errors":         "Why valid is false; empty otherwise.",
	"mock-published.event.errors.path":    "Where in the event the problem is.",
	"mock-published.event.errors.message": "What is wrong there.",
	"mock-published.to":                   "How the consumer took the event; present only with --to.",
	"mock-published.to.url":               "The consumer's address.",
	"mock-published.to.status":            "The status it answered with; left out when it could not be reached.",
	"mock-published.to.error":             "Why it could not be reached; left out when it answered.",
	"mock-types.types":                    "What the mock can publish, by type, sorted.",
	"mock-types.types.type":               "The name of a message in the contracts.",
	"mock-types.types.data":               "The payload it publishes first: the message's example, or one built from its schema.",
	"mock-types.types.valid":              "That payload against its own contract; false means the message needs an example.",
	"mock-types.types.errors":             "Why valid is false; empty otherwise.",
	"mock-types.types.errors.path":        "Where in the payload the problem is.",
	"mock-types.types.errors.message":     "What is wrong there.",
	"cli-error.error":                     "What went wrong, for a person.",
	"cli-error.exit":                      "The exit code: 1 evic could not do what was asked, 2 usage.",
	"cli-error.code":                      "The error's stable code, for example E101.",
	"cli-error.hint":                      "One line on what to do about it.",
	"cli-error.docs":                      "Where the code is documented.",
}

// cliError mirrors what App.Run writes; TestCLIErrorMatchesItsSchema
// holds the two together.
type cliError struct {
	Error string `json:"error"`
	Exit  int    `json:"exit"`
	Code  string `json:"code"`
	Hint  string `json:"hint"`
	Docs  string `json:"docs"`
}

func main() {
	check := flag.Bool("check", false, "fail if the schemas are stale instead of writing them")
	flag.Parse()
	files, err := Files()
	if err == nil {
		err = gen.Sync(files, *check, "task schemas")
	}
	if err != nil {
		log.Fatalf("schemas: %v", err)
	}
}

// Schemas builds every schema, by name.
func Schemas() (map[string]*jsonschema.Schema, error) {
	shapes := server.Shapes()
	for name, shape := range mock.Shapes() {
		shapes[name] = shape
	}
	shapes["cli-error"] = cliError{}
	opts := &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
		// The payload is whatever the publisher sent.
		reflect.TypeFor[json.RawMessage](): {},
	}}
	out := map[string]*jsonschema.Schema{}
	used := map[string]bool{}
	for name, shape := range shapes {
		s, err := jsonschema.ForType(reflect.TypeOf(shape), opts)
		if err != nil {
			return nil, err
		}
		s.Schema, s.ID, s.Title = draft, BaseURL+name+".schema.json", titles[name]
		if s.Title == "" {
			return nil, fmt.Errorf("%s has no title", name)
		}
		if err := describe(s, name, used); err != nil {
			return nil, err
		}
		out[name] = s
	}
	for path := range descriptions {
		if !used[path] {
			return nil, fmt.Errorf("the description for %s matches no property", path)
		}
	}
	// A client must ignore fields it does not know: answers only grow.
	for name, s := range out {
		switch name {
		case "search":
			s.Required = nil // every field of a query is optional
			continue
		case "mock":
			s.Required = []string{"type"} // data is laid over the example only when given
			continue
		}
		open(s)
	}
	return out, nil
}

// describe gives every property its description, by dotted path. An
// event inside events is described once, under event.
func describe(s *jsonschema.Schema, path string, used map[string]bool) error {
	if s.Items != nil {
		if err := describe(s.Items, path, used); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		at := path + "." + name
		if path == "events.events" {
			at = "event." + name
		}
		text, ok := descriptions[at]
		if !ok {
			return fmt.Errorf("%s has no description in scripts/schemas", at)
		}
		used[at] = true
		prop := s.Properties[name]
		prop.Description = text
		// evic writes [] where a Go slice is empty, never null.
		if slices.Contains(prop.Types, "array") && !strings.HasPrefix(at, "search.") {
			prop.Types, prop.Type = nil, "array"
		}
		if err := describe(prop, at, used); err != nil {
			return err
		}
	}
	return nil
}

// open lets a schema's objects hold properties it does not name.
func open(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if s.Properties != nil {
		s.AdditionalProperties = nil
	}
	for _, p := range s.Properties {
		open(p)
	}
	open(s.Items)
}

// Files renders the schemas as the files on disk hold them.
func Files() (map[string]string, error) {
	all, err := Schemas()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for name, s := range all {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(s); err != nil {
			return nil, err
		}
		out[Dir+"/"+name+".schema.json"] = b.String()
	}
	return out, nil
}
