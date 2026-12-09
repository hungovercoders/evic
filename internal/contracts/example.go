// Example payloads: what evic mock publishes. A message's own examples
// come first, since whoever wrote the contract knows what a real event
// looks like; without one, a payload is built from the schema.

package contracts

import (
	"encoding/json"
	"math"
	"strings"
)

// depth is how far Example follows a schema into itself: a recursive
// schema stops there, with only what is required.
const depth = 6

// payloads picks the payload out of each of a message's examples.
func payloads(node any) []any {
	list, _ := node.([]any)
	var out []any
	for _, item := range list {
		if example, ok := item.(map[string]any); ok {
			if payload, has := example["payload"]; has {
				out = append(out, payload)
			}
		}
	}
	return out
}

// Example is a payload for the event type: the nth of the examples its
// message gives, going round them, or one built from its schema when it
// gives none. ok is false when no contract covers the type.
//
// A built payload follows the schema's types, required properties,
// enums, constants, defaults, formats and bounds. It does not follow a
// pattern or a condition (if, not, dependentRequired), so it is checked
// by whoever publishes it: Validate says whether it holds.
func (s *Set) Example(eventType string, n int) (data json.RawMessage, ok bool) {
	if s == nil {
		return nil, false
	}
	schema, ok := s.raw[eventType]
	if !ok {
		return nil, false
	}
	var payload any
	if given := s.examples[eventType]; len(given) > 0 {
		payload = given[((n%len(given))+len(given))%len(given)]
	} else {
		defs, _ := schema["$defs"].(map[string]any)
		payload = builder{defs: defs}.build(schema, depth)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	return raw, true
}

// builder makes a value a schema allows.
type builder struct {
	defs map[string]any
}

func (b builder) build(node any, left int) any {
	schema, ok := node.(map[string]any)
	if !ok {
		return map[string]any{} // true, or nothing: anything will do
	}
	if ref, ok := schema["$ref"].(string); ok {
		if left <= 0 {
			return nil
		}
		return b.build(b.defs[strings.TrimPrefix(ref, "#/$defs/")], left-1)
	}
	if value, given := stated(schema); given {
		return value
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		if list, _ := schema[key].([]any); len(list) > 0 {
			return b.build(list[0], left)
		}
	}
	return b.typed(schema, left)
}

// stated is the value a schema names outright: its constant, its
// default, or the first of its examples or its enum.
func stated(schema map[string]any) (any, bool) {
	for _, key := range []string{"const", "default"} {
		if v, has := schema[key]; has {
			return v, true
		}
	}
	for _, key := range []string{"examples", "enum"} {
		if list, _ := schema[key].([]any); len(list) > 0 {
			return list[0], true
		}
	}
	return nil, false
}

// typed builds a value of the schema's type.
func (b builder) typed(schema map[string]any, left int) any {
	switch kind(schema) {
	case "object":
		return b.object(schema, left)
	case "array":
		return b.array(schema, left)
	case "string":
		return text(schema)
	case "integer":
		return number(schema, true)
	case "number":
		return number(schema, false)
	case "boolean":
		return true
	case "null":
		return nil
	}
	if all, _ := schema["allOf"].([]any); len(all) > 0 {
		return b.all(all, left)
	}
	return map[string]any{}
}

// kind is the schema's type: the first that is not null when it lists
// several, and what its other keywords imply when it names none.
func kind(schema map[string]any) string {
	switch t := schema["type"].(type) {
	case string:
		return t
	case []any:
		for _, item := range t {
			if name, _ := item.(string); name != "" && name != "null" {
				return name
			}
		}
		return "null"
	}
	switch {
	case schema["properties"] != nil || schema["required"] != nil:
		return "object"
	case schema["items"] != nil:
		return "array"
	}
	return ""
}

// all merges what each schema of an allOf builds, when they are
// objects; otherwise the first is as good as any.
func (b builder) all(schemas []any, left int) any {
	merged := map[string]any{}
	for i, schema := range schemas {
		value := b.build(schema, left)
		object, ok := value.(map[string]any)
		if !ok {
			if i == 0 {
				return value
			}
			continue
		}
		for k, v := range object {
			merged[k] = v
		}
	}
	return merged
}

// object gives every property a value, and past the depth only the
// required ones, which is where a schema that holds itself ends.
func (b builder) object(schema map[string]any, left int) any {
	out := map[string]any{}
	if all, _ := schema["allOf"].([]any); len(all) > 0 {
		if merged, ok := b.all(all, left).(map[string]any); ok {
			out = merged
		}
	}
	required := map[string]bool{}
	for _, name := range list(schema["required"]) {
		required[name] = true
	}
	properties, _ := schema["properties"].(map[string]any)
	for name, property := range properties {
		if left <= 1 && !required[name] {
			continue
		}
		out[name] = b.build(property, left-1)
	}
	for name := range required {
		if _, has := out[name]; !has {
			out[name] = "string"
		}
	}
	return out
}

func (b builder) array(schema map[string]any, left int) any {
	n := 1
	if least, ok := float(schema["minItems"]); ok && least > 1 {
		n = int(least)
	}
	if left <= 1 {
		if least, _ := float(schema["minItems"]); least == 0 {
			n = 0
		}
	}
	out := make([]any, 0, n)
	for range n {
		out = append(out, b.build(schema["items"], left-1))
	}
	return out
}

// formats are values for the string formats a contract is likely to use.
var formats = map[string]string{
	"date-time": "2026-01-01T00:00:00Z", "date": "2026-01-01", "time": "00:00:00Z", "duration": "PT1S",
	"uuid": "00000000-0000-4000-8000-000000000000", "email": "someone@example.com", "idn-email": "someone@example.com",
	"uri": "https://example.com/", "iri": "https://example.com/", "uri-reference": "/", "hostname": "example.com",
	"ipv4": "192.0.2.1", "ipv6": "2001:db8::1",
}

// text is a string of a length the schema allows, in its format when it
// names one.
func text(schema map[string]any) string {
	if format, _ := schema["format"].(string); formats[format] != "" {
		return formats[format]
	}
	out := "string"
	if least, ok := float(schema["minLength"]); ok && int(least) > len(out) {
		out += strings.Repeat("x", int(least)-len(out))
	}
	if most, ok := float(schema["maxLength"]); ok && int(most) >= 0 && int(most) < len(out) {
		out = out[:int(most)]
	}
	return out
}

// number is a number within the schema's bounds: its minimum when it
// has one, otherwise 1, or its maximum when that is less.
func number(schema map[string]any, whole bool) any {
	value := 1.0
	if least, ok := float(schema["minimum"]); ok {
		value = least
	}
	if above, ok := float(schema["exclusiveMinimum"]); ok && value <= above {
		value = above + 1
		if !whole {
			if most, has := float(schema["maximum"]); has && value > most {
				value = (above + most) / 2
			}
		}
	}
	if most, ok := float(schema["maximum"]); ok && value > most {
		value = most
	}
	if below, ok := float(schema["exclusiveMaximum"]); ok && value >= below {
		value = below - 1
	}
	if step, ok := float(schema["multipleOf"]); ok && step > 0 {
		value = math.Ceil(value/step) * step
	}
	if whole {
		return int64(math.Ceil(value))
	}
	return value
}

// float reads a number a YAML or JSON document held.
func float(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	}
	return 0, false
}

// list reads an array of strings.
func list(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}
