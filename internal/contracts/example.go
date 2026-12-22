// Example payloads: what evic mock publishes. A message's own examples
// come first, since whoever wrote the contract knows what a real event
// looks like; without one, a payload is built from the schema.

package contracts

import (
	"encoding/json"
	"math"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"
)

// depth is how many objects and arrays Example goes into, one inside
// another: a recursive schema stops there, with only what is required.
// hops is how many references in a row it follows, which only references
// that go round in a circle exceed.
const (
	depth = 6
	hops  = 32
)

// filler stands in for a property a schema requires and does not
// describe. It gives way to a real value for the same property, which
// another branch of an allOf may hold.
type filler string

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
// enums, constants, defaults, formats and bounds, and a string's pattern
// where one can be written out (see matching). It does not follow
// uniqueItems, minProperties or a condition (if, not, dependentRequired),
// so it is checked by whoever publishes it: Validate says whether it
// holds.
func (s *Set) Example(eventType string, n int) (data json.RawMessage, ok bool) {
	payload, e := s.example(eventType, n)
	if e == nil {
		return nil, false
	}
	if e.cloudEvent {
		// The message's payload is the CloudEvent: its data is the event's.
		event, _ := payload.(map[string]any)
		payload = event["data"]
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	return raw, true
}

// CloudEvent is the whole CloudEvent of a message whose payload
// describes one, chosen or built as Example chooses a payload: the
// attributes the contract asks for beside the data. ok is false for a
// type whose message describes only its data.
func (s *Set) CloudEvent(eventType string, n int) (event map[string]any, ok bool) {
	payload, e := s.example(eventType, n)
	if e == nil || !e.cloudEvent {
		return nil, false
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	// A copy: what comes back is changed by whoever publishes it.
	if json.Unmarshal(raw, &event) != nil || event == nil {
		event = map[string]any{}
	}
	return event, true
}

// example is the nth payload of the type's message, as the message
// gives it or as its schema builds it, and the entry it came from; nil
// when no contract covers the type.
func (s *Set) example(eventType string, n int) (any, *entry) {
	if s == nil {
		return nil, nil
	}
	e, ok := s.entries[eventType]
	if !ok {
		return nil, nil
	}
	if given := e.examples; len(given) > 0 {
		return given[((n%len(given))+len(given))%len(given)], e
	}
	defs, _ := e.raw["$defs"].(map[string]any)
	return builder{defs: defs, within: map[string]bool{}, built: new(int)}.build(e.raw, depth), e
}

// builder makes a value a schema allows.
type builder struct {
	defs map[string]any
	// within holds the references being built, so one that comes round
	// to itself is seen.
	within map[string]bool
	// built counts the values made so far. A document is someone else's
	// as often as not, and one whose schema asks for a million items,
	// or holds itself through allOf, is not built past mostValues.
	built *int
}

const (
	// mostValues is how many values one payload is made of at the outside.
	mostValues = 10_000
	// longest is the longest array or string built to meet a minimum.
	// A payload that needs more is reported as one evic cannot build.
	longest = 1_000
)

func (b builder) build(node any, left int) any {
	schema, ok := node.(map[string]any)
	if !ok {
		return map[string]any{} // true, or nothing: anything will do
	}
	if *b.built++; *b.built > mostValues {
		return nil
	}
	schema, refs := b.resolve(schema)
	if schema == nil {
		return nil
	}
	if value, given := stated(schema); given {
		return value
	}
	for _, ref := range refs {
		if b.within[ref] {
			left = min(left, 1) // a schema that holds itself: only what it requires
			continue
		}
		b.within[ref] = true
		defer delete(b.within, ref)
	}
	// Past the depth a reference to more structure ends. One to a string
	// or a number is still worth following.
	if len(refs) > 0 && left <= 0 && !scalar(kind(schema)) {
		return nil
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		if list, _ := schema[key].([]any); len(list) > 0 {
			return b.either(schema, list[0], left)
		}
	}
	return b.typed(schema, left)
}

// resolve follows references to the schema they end at, and names
// those it followed. It gives nil for one that leads nowhere or round
// in a circle.
func (b builder) resolve(schema map[string]any) (map[string]any, []string) {
	var refs []string
	for {
		ref, ok := schema["$ref"].(string)
		if !ok {
			return schema, refs
		}
		next, found := b.defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
		if !found || len(refs) == hops {
			return nil, refs
		}
		schema, refs = next, append(refs, ref)
	}
}

func scalar(kind string) bool {
	switch kind {
	case "string", "integer", "number", "boolean", "null":
		return true
	}
	return false
}

// either builds a schema that offers a choice, taking the first. What
// the schema says beside the choice holds as well, so an object keeps
// its own properties and gains the choice's.
func (b builder) either(schema map[string]any, choice any, left int) any {
	chosen := b.build(choice, left)
	if kind(schema) == "" && schema["allOf"] == nil {
		return chosen
	}
	own := b.typed(schema, left)
	object, ok := own.(map[string]any)
	if !ok {
		return own
	}
	if more, ok := chosen.(map[string]any); ok {
		lay(object, more)
	}
	return object
}

// lay puts one object's properties over another's. A filler never
// replaces a value.
func lay(onto, from map[string]any) {
	for k, v := range from {
		if _, placeholder := v.(filler); placeholder {
			if _, has := onto[k]; has {
				continue
			}
		}
		onto[k] = v
	}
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
		lay(merged, object)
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
			out[name] = filler("string")
		}
	}
	return out
}

func (b builder) array(schema map[string]any, left int) any {
	n := 1
	if least, ok := float(schema["minItems"]); ok && least > 1 {
		n = int(min(least, longest))
	}
	if left <= 1 {
		if least, _ := float(schema["minItems"]); least == 0 {
			n = 0
		}
	}
	if most, ok := float(schema["maxItems"]); ok && most >= 0 && int(most) < n {
		n = int(most)
	}
	out := make([]any, 0, n)
	for range n {
		if *b.built > mostValues {
			break
		}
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

// text is a string the schema allows: of its format when it names one,
// of a length within its bounds, and matching its pattern when one can
// be written out.
func text(schema map[string]any) string {
	out := plain(schema)
	pattern, _ := schema["pattern"].(string)
	if pattern == "" {
		return out
	}
	re, err := regexp.Compile(pattern)
	if err != nil || re.MatchString(out) {
		return out // not a pattern Go reads, which the validator will say
	}
	if made, ok := matching(pattern); ok && re.MatchString(made) && within(schema, made) {
		return made
	}
	return out
}

// plain is a string of the schema's format and length, whatever its
// pattern says.
func plain(schema map[string]any) string {
	if format, _ := schema["format"].(string); formats[format] != "" {
		return formats[format]
	}
	out := "string"
	if least, ok := float(schema["minLength"]); ok && least > float64(len(out)) {
		out += strings.Repeat("x", int(min(least, longest))-len(out))
	}
	if most, ok := float(schema["maxLength"]); ok && int(most) >= 0 && int(most) < len(out) {
		out = out[:int(most)]
	}
	return out
}

// within reports whether a string is of a length the schema allows.
func within(schema map[string]any, s string) bool {
	n := float64(utf8.RuneCountInString(s))
	if least, ok := float(schema["minLength"]); ok && n < least {
		return false
	}
	if most, ok := float(schema["maxLength"]); ok && n > most {
		return false
	}
	return true
}

// matching writes out a string a pattern matches: the shortest way
// through it, taking the first of each choice and a letter or a digit
// from each class where it holds one. ok is false for a pattern Go's
// syntax does not read (a lookahead, a backreference) or one that
// needs more than longest characters; whoever calls checks the result,
// since an anchor or a word boundary is taken on trust.
func matching(pattern string) (string, bool) {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return "", false
	}
	var out strings.Builder
	if !spell(&out, re.Simplify()) {
		return "", false
	}
	return out.String(), true
}

// spell adds what one node of a pattern matches, and reports whether
// the whole is still short enough to be worth having.
func spell(out *strings.Builder, re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpLiteral:
		out.WriteString(string(re.Rune))
	case syntax.OpCharClass:
		out.WriteRune(member(re.Rune))
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		out.WriteByte('x')
	case syntax.OpCapture, syntax.OpPlus:
		return spell(out, re.Sub[0])
	case syntax.OpRepeat:
		for range re.Min {
			if !spell(out, re.Sub[0]) {
				return false
			}
		}
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if !spell(out, sub) {
				return false
			}
		}
	case syntax.OpAlternate:
		return spell(out, re.Sub[0])
	case syntax.OpNoMatch:
		return false
	}
	// A star, a question mark and an empty match are met by nothing; an
	// anchor and a word boundary take no characters.
	return out.Len() <= longest
}

// member picks a character from a class, given as pairs of bounds: a
// letter or a digit when it holds one, since those read as a value,
// and its first character otherwise.
func member(ranges []rune) rune {
	for _, want := range "a0Ax-_ " {
		for i := 0; i+1 < len(ranges); i += 2 {
			if ranges[i] <= want && want <= ranges[i+1] {
				return want
			}
		}
	}
	if len(ranges) > 0 {
		return ranges[0]
	}
	return 'x'
}

// number is a number within the schema's bounds: its minimum when it
// has one, otherwise 1, or its maximum when that is less.
func number(schema map[string]any, whole bool) any {
	value := floor(schema, whole)
	if most, ok := float(schema["maximum"]); ok && value > most {
		value = most
	}
	if below, ok := float(schema["exclusiveMaximum"]); ok && value >= below {
		value = below - 1
		// A range narrower than one: take its middle.
		if under, has := lowest(schema); has && value <= under && !whole {
			value = (under + below) / 2
		}
	}
	if step, ok := float(schema["multipleOf"]); ok && step > 0 {
		value = math.Ceil(value/step) * step
	}
	if whole {
		return int64(math.Ceil(value))
	}
	return value
}

// floor is the least number the schema's lower bounds allow, or 1 when
// it has none.
func floor(schema map[string]any, whole bool) float64 {
	value := 1.0
	if least, ok := float(schema["minimum"]); ok {
		value = least
	}
	if above, ok := float(schema["exclusiveMinimum"]); ok && value <= above {
		value = above + 1
		if most, has := float(schema["maximum"]); has && value > most && !whole {
			value = (above + most) / 2
		}
	}
	return value
}

// lowest is the greater of a schema's two lower bounds.
func lowest(schema map[string]any) (float64, bool) {
	least, ok := float(schema["minimum"])
	if above, open := float(schema["exclusiveMinimum"]); open && (!ok || above > least) {
		return above, true
	}
	return least, ok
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
