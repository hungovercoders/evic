// What a contract says an event holds, read without an event: `evic
// check` asks it whether a condition names a field that can be there.

package contracts

import "sort"

// Step is one step of a path into a payload: a key, or any index into an
// array.
type Step struct {
	Key   string
	Index bool
}

// Answer is what a schema says of a path.
type Answer int

// Undeclared is a path the schema leaves no room for: an object whose
// properties are listed, and this is not one. Open is a path the schema
// neither lists nor rules out (a schema with no properties, or one that
// says additionalProperties). Declared is a path it lists.
const (
	Undeclared Answer = iota
	Open
	Declared
)

// Knows reports whether a message is named for the event type.
func (s *Set) Knows(eventType string) bool {
	if s == nil {
		return false
	}
	_, ok := s.entries[eventType]
	return ok
}

// Declares says whether the payload schema of the event type's message
// has the path. When the answer is Undeclared, near is the properties
// the schema does list where the path went wrong, sorted.
//
// A schema that lists properties is read as listing all of them, though
// JSON Schema allows others unless additionalProperties is false: a
// condition on a property nobody declared is far more often a slip than
// a use of that allowance.
func (s *Set) Declares(eventType string, path []Step) (answer Answer, near []string) {
	if s == nil {
		return Open, nil
	}
	e, ok := s.entries[eventType]
	if !ok {
		return Open, nil
	}
	if e.cloudEvent {
		// The payload describes the CloudEvent: a path into data starts there.
		path = append([]Step{{Key: "data"}}, path...)
	}
	defs, _ := e.raw["$defs"].(map[string]any)
	return reader{defs: defs}.declares(e.raw, path)
}

type reader struct{ defs map[string]any }

func (r reader) declares(node any, path []Step) (Answer, []string) {
	if len(path) == 0 {
		return Declared, nil
	}
	var branches []map[string]any
	r.branches(node, hops, &branches)
	if len(branches) == 0 {
		return Open, nil // true, or nothing a path could be read from
	}
	if path[0].Index {
		return r.element(branches, path[1:])
	}
	return r.property(branches, path[0].Key, path[1:])
}

// property looks for a key among the branches' properties.
func (r reader) property(branches []map[string]any, key string, rest []Step) (Answer, []string) {
	best, found := Undeclared, false
	var near, siblings []string
	for _, b := range branches {
		props, _ := b["properties"].(map[string]any)
		if next, has := props[key]; has {
			found = true
			answer, n := r.declares(next, rest)
			best = max(best, answer)
			near = append(near, n...)
			continue
		}
		for name := range props {
			siblings = append(siblings, name)
		}
	}
	switch {
	case found && best != Undeclared:
		return best, nil
	case found:
		return Undeclared, sorted(near)
	case roomForMore(branches):
		return Open, nil
	}
	return Undeclared, sorted(siblings)
}

// roomForMore reports whether a key no branch lists could still be
// there: one of them says additional or pattern properties, or none
// lists any and none says the value is something other than an object.
func roomForMore(branches []map[string]any) bool {
	listed, closed := false, false
	for _, b := range branches {
		if extra, has := b["additionalProperties"]; has && extra != false {
			return true
		}
		if _, has := b["patternProperties"]; has {
			return true
		}
		props, _ := b["properties"].(map[string]any)
		listed = listed || len(props) > 0
		if _, has := b["items"]; has || isScalar(b) || b["type"] == "array" {
			closed = true
		}
	}
	return !listed && !closed
}

// element looks for what an array's elements are.
func (r reader) element(branches []map[string]any, rest []Step) (Answer, []string) {
	best, found, closed := Undeclared, false, false
	var near []string
	try := func(node any) {
		found = true
		answer, n := r.declares(node, rest)
		best = max(best, answer)
		near = append(near, n...)
	}
	for _, b := range branches {
		if items, has := b["items"]; has {
			try(items)
		}
		prefix, _ := b["prefixItems"].([]any)
		for _, item := range prefix {
			try(item)
		}
		if _, has := b["properties"]; has || isScalar(b) || b["type"] == "object" {
			closed = true
		}
	}
	switch {
	case found && best != Undeclared:
		return best, nil
	case found:
		return Undeclared, sorted(near)
	case closed:
		return Undeclared, nil
	}
	return Open, nil
}

// branches collects the schemas that all describe one value: the node
// itself, what it refers to, and each member of its allOf, anyOf and
// oneOf and its then and else.
func (r reader) branches(node any, left int, out *[]map[string]any) {
	schema, ok := node.(map[string]any)
	if !ok || left == 0 {
		return
	}
	if ref, is := schema["$ref"].(string); is {
		const lead = "#/$defs/"
		if len(ref) > len(lead) {
			r.branches(r.defs[ref[len(lead):]], left-1, out)
		}
		return
	}
	*out = append(*out, schema)
	for _, word := range []string{"allOf", "anyOf", "oneOf"} {
		list, _ := schema[word].([]any)
		for _, member := range list {
			r.branches(member, left-1, out)
		}
	}
	for _, word := range []string{"then", "else"} {
		if member, has := schema[word]; has {
			r.branches(member, left-1, out)
		}
	}
}

// isScalar reports a schema that says its value is not an object or an
// array.
func isScalar(schema map[string]any) bool {
	switch schema["type"] {
	case "string", "number", "integer", "boolean", "null":
		return true
	}
	return false
}

func sorted(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	out := names[:1]
	for _, n := range names[1:] {
		if n != out[len(out)-1] {
			out = append(out, n)
		}
	}
	return out
}
