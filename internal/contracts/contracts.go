// Package contracts reads AsyncAPI 3 documents and checks an event
// against the schema of its message: the one named after its type, or
// the one whose payload describes a CloudEvent of that type. The reader
// is a hand-written walker over the parts evic needs (messages, their
// payloads and $refs), not an AsyncAPI library.
package contracts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"gopkg.in/yaml.v3"
)

// Problem is one way a payload broke its contract. Path is where in the
// event, written as a `where` path (data.items[].sku).
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Set is the message schemas found in a contracts directory, by event
// type. A nil Set validates nothing.
type Set struct {
	entries map[string]*entry
	files   *files // where a $ref to another file is read from
}

// entry is what the set holds for one event type.
type entry struct {
	// schema is what an event of the type is held to: its data, or for
	// a CloudEvent entry the whole CloudEvent.
	schema *jsonschema.Resolved
	origin string // where its message is defined
	// What Example builds a payload from: the message's schema as it
	// was compiled, and the payloads of the examples it gives.
	raw      map[string]any
	examples []any
	// cloudEvent marks a message whose payload describes the whole
	// CloudEvent and not only its data, whatever it is named.
	// data is then the schema of the data property, for an event that
	// came with no envelope to hold to the rest; nil when the payload
	// says nothing of data.
	cloudEvent bool
	data       *jsonschema.Resolved
	// fixes is the CloudEvent type the payload fixes, on the entry
	// under the message's name; listed says that name is one of
	// Types, which it is not once the message is listed by that type.
	fixes  string
	listed bool
}

func newSet() *Set {
	return &Set{entries: map[string]*entry{}}
}

// Load reads every AsyncAPI 3 document (.yaml, .yml or .json) under dir.
// Files that are not AsyncAPI documents are skipped; a directory holding
// no message with a payload is an error, since nothing would be checked.
func Load(dir string) (*Set, error) {
	set := newSet()
	set.files = newFiles(dir)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".yaml", ".yml", ".json":
			return set.load(path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(set.entries) == 0 {
		return nil, fmt.Errorf("%s holds no AsyncAPI 3 message with a payload", dir)
	}
	set.byType(nil)
	return set, nil
}

// Types lists the event types the set can validate, sorted. A message
// whose payload fixes a CloudEvent type is listed by that type, not by
// its name.
func (s *Set) Types() []string {
	if s == nil {
		return nil
	}
	types := make([]string, 0, len(s.entries))
	for t, e := range s.entries {
		if e.listed {
			types = append(types, t)
		}
	}
	sort.Strings(types)
	return types
}

// Validate checks a payload against the contract for its event type. It
// returns nil when no contract covers the type.
func (s *Set) Validate(eventType string, data json.RawMessage) (*bool, []Problem) {
	return s.ValidateEvent(eventType, data, nil)
}

// ValidateEvent checks an event against the contract for its type: its
// data, and for a message whose payload describes a CloudEvent, the
// CloudEvent it came as, when it came as one (nil otherwise). It returns
// nil when no contract covers the type.
func (s *Set) ValidateEvent(eventType string, data, cloudEvent json.RawMessage) (*bool, []Problem) {
	if s == nil {
		return nil, nil
	}
	e, ok := s.entries[eventType]
	if !ok {
		return nil, nil
	}
	schema, subject, root := e.schema, data, "data"
	if e.cloudEvent {
		if cloudEvent != nil {
			subject, root = cloudEvent, ""
		} else {
			schema = e.data
		}
	}
	valid := true
	var instance any
	if err := json.Unmarshal(subject, &instance); err != nil {
		valid = false
		return &valid, []Problem{{Path: "data", Message: "the payload is not JSON"}}
	}
	if schema == nil {
		return &valid, nil // a CloudEvent whose contract says nothing of its data
	}
	if err := schema.Validate(instance); err != nil {
		valid = false
		return &valid, []Problem{problem(root, err.Error())}
	}
	return &valid, nil
}

// Parse reads one AsyncAPI 3 document that is already in memory; name
// stands where its path would in what the set says about it.
func Parse(name string, raw []byte) (*Set, error) {
	set := newSet()
	if err := set.add(name, raw, nil); err != nil {
		return nil, err
	}
	if len(set.entries) == 0 {
		return nil, fmt.Errorf("%s holds no AsyncAPI 3 message with a payload", name)
	}
	set.byType(nil)
	return set, nil
}

func (s *Set) load(path string) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the contracts directory is the user's own
	if err != nil {
		return err
	}
	return s.add(path, raw, nil)
}

// add reads one document's messages into the set. With no linter the
// first thing wrong is returned as an error, which is what serving wants;
// with one, each is noted and the reading goes on.
//
// A contracts directory holds other things too: an OpenAPI document, a
// data contract, a list of fixtures. A file that is YAML or JSON and
// not an AsyncAPI document is passed over.
func (s *Set) add(path string, raw []byte, lint *linter) error {
	var parsed any
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		return lint.note(path, "", RuleUnreadable, err.Error(), fmt.Errorf("%s: %w", path, err))
	}
	doc, _ := parsed.(map[string]any)
	version, ok := doc["asyncapi"]
	if !ok {
		return nil
	}
	if v, _ := version.(string); !strings.HasPrefix(v, "3.") {
		text := fmt.Sprintf("asyncapi %v is not supported: evic reads AsyncAPI 3", version)
		return lint.note(path, "/asyncapi", RuleVersion, text, fmt.Errorf("%s: %s", path, text))
	}
	lint.document(path, raw)
	src := &file{path: path, doc: doc}
	for _, m := range messages(doc) {
		if err := s.message(src, m, lint); err != nil {
			return err
		}
	}
	return nil
}

// message reads one message of a document into the set.
func (s *Set) message(src *file, m found, lint *linter) error {
	path := src.path
	msg, at, ref, err := s.files.deref(src, m.node)
	if err != nil {
		return lint.note(path, m.where, RuleRef, err.Error(), fmt.Errorf("%s: %s: %w", path, m.where, err))
	}
	name, where := m.key, m.where
	if ref != "" {
		name, where = refName(ref), m.where
		if at == src {
			where = ref[1:]
		}
	}
	if n, _ := msg["name"].(string); n != "" {
		name = n
	}
	payload, ok := msg["payload"]
	if !ok {
		lint.unchecked(path, where, name)
		return nil
	}
	origin := path + "#" + m.where
	if ref != "" {
		origin = at.path + ref[strings.Index(ref, "#"):]
	}
	if prev, seen := s.entries[name]; seen {
		if prev.origin == origin {
			return nil
		}
		text := fmt.Sprintf("message %q is defined twice: %s and %s", name, prev.origin, origin)
		return lint.note(path, where, RuleDuplicate, text, errors.New(text))
	}
	schema, compiled, err := s.files.compile(at, payload)
	if err != nil {
		return lint.note(path, where, RuleSchema, fmt.Sprintf("message %q: %v", name, err), fmt.Errorf("%s: message %q: %w", path, name, err))
	}
	e := &entry{schema: schema, origin: origin, raw: compiled, examples: payloads(msg["examples"]), listed: true}
	contentType, _ := msg["contentType"].(string)
	if contentType == "" {
		contentType, _ = src.doc["defaultContentType"].(string)
	}
	if e.cloudEvent, e.fixes = cloudEvent(compiled, contentType); e.cloudEvent {
		if data := dataSchema(compiled); data != nil {
			if resolved, err := resolve(data); err == nil {
				e.data = resolved
			}
		}
	}
	s.entries[name] = e
	lint.examples(s, path, where, name)
	return nil
}

// refName is the name a reference gives what it points at: the last
// step of its pointer, or the file's name when it has none.
func refName(ref string) string {
	file, pointer, _ := strings.Cut(ref, "#")
	if i := strings.LastIndex(pointer, "/"); i >= 0 && pointer[i+1:] != "" {
		return pointer[i+1:]
	}
	base := filepath.Base(filepath.FromSlash(file))
	return strings.TrimSuffix(base, filepath.Ext(base))
}

type found struct {
	key   string
	where string
	node  any
}

// messages collects components.messages and every channel's messages, in
// a stable order.
func messages(doc map[string]any) []found {
	var out []found
	add := func(where string, node any) {
		m, _ := node.(map[string]any)
		for _, key := range sortedKeys(m) {
			out = append(out, found{key: key, where: where + "/" + key, node: m[key]})
		}
	}
	if components, ok := doc["components"].(map[string]any); ok {
		add("/components/messages", components["messages"])
	}
	channels, _ := doc["channels"].(map[string]any)
	for _, name := range sortedKeys(channels) {
		if channel, ok := channels[name].(map[string]any); ok {
			add("/channels/"+name+"/messages", channel["messages"])
		}
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// problem turns the validator's error, a chain of schema locations ending
// in the rule that failed, into a path in the event and a message.
//
// root is what the schema was held against: data, or nothing for a
// whole CloudEvent, whose paths then start at its attributes.
func problem(root, text string) Problem {
	const lead = "validating "
	path, prev := root, ""
	for strings.HasPrefix(text, lead) {
		loc, rest, ok := strings.Cut(text[len(lead):], ": ")
		if !ok {
			break
		}
		if step, nested := strings.CutPrefix(loc, prev+"/"); nested && prev != "" {
			path += steps(step)
		}
		prev, text = loc, rest
	}
	return Problem{Path: strings.TrimPrefix(path, "."), Message: text}
}

// steps converts the part of a schema pointer below its parent into path
// segments: properties/x is .x, items is [], prefixItems/2 is [2].
func steps(pointer string) string {
	parts := strings.Split(pointer, "/")
	out := ""
	for i := 0; i < len(parts); i++ {
		switch {
		case parts[i] == "properties" && i+1 < len(parts):
			i++
			out += "." + strings.NewReplacer("~1", "/", "~0", "~").Replace(parts[i])
		case parts[i] == "items":
			out += "[]"
		case parts[i] == "prefixItems" && i+1 < len(parts):
			i++
			out += "[" + parts[i] + "]"
		}
	}
	return out
}
