// Package contracts reads AsyncAPI 3 documents and checks an event's
// payload against the schema of the message named after its type. The
// reader is a hand-written walker over the parts evic needs (messages,
// their payloads and local $refs), not an AsyncAPI library.
package contracts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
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
	schemas map[string]*jsonschema.Resolved
	origin  map[string]string // event type -> where its message is defined
	// What Example builds a payload from: each message's schema as it
	// was compiled, and the payloads of the examples it gives.
	raw      map[string]map[string]any
	examples map[string][]any
}

func newSet() *Set {
	return &Set{schemas: map[string]*jsonschema.Resolved{}, origin: map[string]string{},
		raw: map[string]map[string]any{}, examples: map[string][]any{}}
}

// Load reads every AsyncAPI 3 document (.yaml, .yml or .json) under dir.
// Files that are not AsyncAPI documents are skipped; a directory holding
// no message with a payload is an error, since nothing would be checked.
func Load(dir string) (*Set, error) {
	set := newSet()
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
	if len(set.schemas) == 0 {
		return nil, fmt.Errorf("%s holds no AsyncAPI 3 message with a payload", dir)
	}
	return set, nil
}

// Types lists the event types the set can validate, sorted.
func (s *Set) Types() []string {
	if s == nil {
		return nil
	}
	types := make([]string, 0, len(s.schemas))
	for t := range s.schemas {
		types = append(types, t)
	}
	sort.Strings(types)
	return types
}

// Validate checks a payload against the contract for its event type. It
// returns nil when no contract covers the type.
func (s *Set) Validate(eventType string, data json.RawMessage) (*bool, []Problem) {
	if s == nil {
		return nil, nil
	}
	schema, ok := s.schemas[eventType]
	if !ok {
		return nil, nil
	}
	valid := true
	var instance any
	if err := json.Unmarshal(data, &instance); err != nil {
		valid = false
		return &valid, []Problem{{Path: "data", Message: "the payload is not JSON"}}
	}
	if err := schema.Validate(instance); err != nil {
		valid = false
		return &valid, []Problem{problem(err.Error())}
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
	if len(set.schemas) == 0 {
		return nil, fmt.Errorf("%s holds no AsyncAPI 3 message with a payload", name)
	}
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
func (s *Set) add(path string, raw []byte, lint *linter) error {
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return lint.note(path, "", RuleUnreadable, err.Error(), fmt.Errorf("%s: %w", path, err))
	}
	version, ok := doc["asyncapi"]
	if !ok {
		return nil
	}
	if v, _ := version.(string); !strings.HasPrefix(v, "3.") {
		text := fmt.Sprintf("asyncapi %v is not supported: evic reads AsyncAPI 3", version)
		return lint.note(path, "/asyncapi", RuleVersion, text, fmt.Errorf("%s: %s", path, text))
	}
	lint.document(path, raw)
	for _, m := range messages(doc) {
		if err := s.message(path, doc, m, lint); err != nil {
			return err
		}
	}
	return nil
}

// message reads one message of a document into the set.
func (s *Set) message(path string, doc map[string]any, m found, lint *linter) error {
	msg, ref, err := deref(doc, m.node)
	if err != nil {
		return lint.note(path, m.where, RuleRef, err.Error(), fmt.Errorf("%s: %s: %w", path, m.where, err))
	}
	name, at := m.key, m.where
	if ref != "" {
		name, at = ref[strings.LastIndex(ref, "/")+1:], ref[1:]
	}
	if n, _ := msg["name"].(string); n != "" {
		name = n
	}
	payload, ok := msg["payload"]
	if !ok {
		lint.unchecked(path, at, name)
		return nil
	}
	origin := path + "#" + m.where
	if ref != "" {
		origin = path + ref
	}
	if prev, seen := s.origin[name]; seen {
		if prev == origin {
			return nil
		}
		text := fmt.Sprintf("message %q is defined twice: %s and %s", name, prev, origin)
		return lint.note(path, at, RuleDuplicate, text, errors.New(text))
	}
	schema, compiled, err := compile(doc, payload)
	if err != nil {
		return lint.note(path, at, RuleSchema, fmt.Sprintf("message %q: %v", name, err), fmt.Errorf("%s: message %q: %w", path, name, err))
	}
	s.schemas[name], s.origin[name] = schema, origin
	s.raw[name], s.examples[name] = compiled, payloads(msg["examples"])
	lint.examples(s, path, at, name)
	return nil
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

// deref follows a node's $ref, if it has one, and reports the pointer it
// ended at.
func deref(doc map[string]any, node any) (map[string]any, string, error) {
	ref := ""
	for range 16 {
		obj, ok := node.(map[string]any)
		if !ok {
			return nil, "", fmt.Errorf("expected an object")
		}
		next, isRef := obj["$ref"].(string)
		if !isRef {
			return obj, ref, nil
		}
		target, err := lookup(doc, next)
		if err != nil {
			return nil, "", err
		}
		node, ref = target, next
	}
	return nil, "", fmt.Errorf("$ref %s goes round in a circle", ref)
}

// lookup resolves a JSON pointer within the document.
func lookup(doc map[string]any, ref string) (any, error) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("$ref %q: only references within the document (#/...) are supported", ref)
	}
	var node any = doc
	for _, part := range strings.Split(ref[2:], "/") {
		part = strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
		obj, ok := node.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("$ref %q points at nothing", ref)
		}
		if node, ok = obj[part]; !ok {
			return nil, fmt.Errorf("$ref %q points at nothing", ref)
		}
	}
	return node, nil
}

// compile turns a message payload into a self-contained JSON Schema: each
// schema it references elsewhere in the document is copied under $defs.
func compile(doc map[string]any, payload any) (*jsonschema.Resolved, map[string]any, error) {
	if multi, ok := payload.(map[string]any); ok {
		if format, has := multi["schemaFormat"].(string); has {
			if !strings.Contains(format, "asyncapi") && !strings.Contains(format, "schema+json") && !strings.Contains(format, "schema+yaml") {
				return nil, nil, fmt.Errorf("schemaFormat %q is not supported: evic validates JSON Schema payloads", format)
			}
			payload = multi["schema"]
		}
	}
	b := bundler{doc: doc, names: map[string]string{}, defs: map[string]any{}}
	root, err := b.rewrite(payload)
	if err != nil {
		return nil, nil, err
	}
	top := map[string]any{"allOf": []any{root}}
	if len(b.defs) > 0 {
		top["$defs"] = b.defs
	}
	text, err := json.Marshal(top)
	if err != nil {
		return nil, nil, fmt.Errorf("the payload schema is not JSON-compatible: %w", err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(text, &schema); err != nil {
		return nil, nil, err
	}
	resolved, err := schema.Resolve(nil)
	return resolved, top, err
}

type bundler struct {
	doc   map[string]any
	names map[string]string // pointer -> name under $defs
	defs  map[string]any
}

func (b *bundler) rewrite(node any) (any, error) {
	switch n := node.(type) {
	case map[string]any:
		if ref, ok := n["$ref"].(string); ok {
			name, err := b.define(ref)
			if err != nil {
				return nil, err
			}
			return map[string]any{"$ref": "#/$defs/" + name}, nil
		}
		out := make(map[string]any, len(n))
		for k, v := range n {
			r, err := b.rewrite(v)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := make([]any, len(n))
		for i, v := range n {
			r, err := b.rewrite(v)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return node, nil
}

// define copies the schema a pointer names under $defs once, however many
// times it is referenced, itself included.
func (b *bundler) define(ref string) (string, error) {
	if name, ok := b.names[ref]; ok {
		return name, nil
	}
	target, err := lookup(b.doc, ref)
	if err != nil {
		return "", err
	}
	name := "d" + strconv.Itoa(len(b.names))
	b.names[ref] = name
	b.defs[name] = true // holds the place while a recursive schema refers to itself
	def, err := b.rewrite(target)
	if err != nil {
		return "", err
	}
	b.defs[name] = def
	return name, nil
}

// problem turns the validator's error, a chain of schema locations ending
// in the rule that failed, into a path in the event and a message.
func problem(text string) Problem {
	const lead = "validating "
	path, prev := "data", ""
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
	return Problem{Path: path, Message: text}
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
