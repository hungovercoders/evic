// Messages that describe a CloudEvent. A contract may give a message
// the schema of the whole CloudEvent, envelope attributes and data
// together, and name the message after what happened rather than after
// the event's type, which the schema fixes with a constant. Such a
// message is found by that type, and an event of it is held to the
// schema as a CloudEvent.

package contracts

import (
	"fmt"
	"sort"
	"strings"
)

// members collects the schemas that must all hold of one value: the
// node, what it refers to, and each member of its allOf. A choice
// (anyOf, oneOf) fixes nothing, so it is not followed.
func members(node any, defs map[string]any, left int, out *[]map[string]any) {
	schema, ok := node.(map[string]any)
	if !ok || left == 0 {
		return
	}
	if ref, is := schema["$ref"].(string); is {
		members(defs[strings.TrimPrefix(ref, "#/$defs/")], defs, left-1, out)
		return
	}
	*out = append(*out, schema)
	all, _ := schema["allOf"].([]any)
	for _, member := range all {
		members(member, defs, left-1, out)
	}
}

// cloudEvent says whether a compiled payload describes a CloudEvent
// and not only its data, and the CloudEvent type it fixes, if any. It
// describes one when the schema requires specversion, or when its
// message's content type is application/cloudevents+json and the schema
// declares specversion or fixes the type: the content type alone is not
// enough, since it is as often given beside a schema of the data.
func cloudEvent(compiled map[string]any, contentType string) (describes bool, fixed string) {
	defs, _ := compiled["$defs"].(map[string]any)
	var all []map[string]any
	members(compiled, defs, hops, &all)
	requires, declares := false, false
	for _, schema := range all {
		for _, name := range list(schema["required"]) {
			requires = requires || name == "specversion"
		}
		properties, _ := schema["properties"].(map[string]any)
		if _, has := properties["specversion"]; has {
			declares = true
		}
		var one []map[string]any
		members(properties["type"], defs, hops, &one)
		for _, t := range one {
			if value, ok := t["const"].(string); ok {
				fixed = value
			} else if choice, _ := t["enum"].([]any); len(choice) == 1 {
				if value, ok := choice[0].(string); ok {
					fixed = value
				}
			}
		}
	}
	typed := strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/cloudevents")
	describes = requires || typed && (declares || fixed != "")
	if !describes {
		fixed = ""
	}
	return describes, fixed
}

// dataSchema is what a payload that describes a CloudEvent says of its
// data: every schema its members give the data property, together. Nil
// when none does.
func dataSchema(compiled map[string]any) map[string]any {
	defs, _ := compiled["$defs"].(map[string]any)
	var all []map[string]any
	members(compiled, defs, hops, &all)
	var said []any
	for _, schema := range all {
		properties, _ := schema["properties"].(map[string]any)
		if data, has := properties["data"]; has {
			said = append(said, data)
		}
	}
	if len(said) == 0 {
		return nil
	}
	top := map[string]any{"allOf": said}
	if len(defs) > 0 {
		top["$defs"] = defs
	}
	return top
}

// byType lists each message that fixes a CloudEvent type under that
// type as well as its name, once every document is read. A type that is already a
// message's name stays that message's, and one that two messages fix
// is left to neither: an event must not get its verdict from whichever
// was read first.
func (s *Set) byType(lint *linter) {
	fixing := map[string][]string{}
	for name, e := range s.entries {
		if e.fixes != "" && e.fixes != name {
			fixing[e.fixes] = append(fixing[e.fixes], name)
		}
	}
	for eventType, names := range fixing {
		if _, taken := s.entries[eventType]; taken {
			continue
		}
		if len(names) > 1 {
			sort.Strings(names)
			lint.ambiguous(s, eventType, names)
			continue
		}
		named := s.entries[names[0]]
		e := *named
		s.entries[eventType], named.listed = &e, false
	}
}

// ambiguous reports a CloudEvent type that more than one message fixes.
func (l *linter) ambiguous(s *Set, eventType string, names []string) {
	if l == nil {
		return
	}
	path, _, _ := strings.Cut(s.entries[names[0]].origin, "#")
	l.add(Finding{File: path, Severity: Warning, Rule: RuleAmbiguous,
		Message: fmt.Sprintf("messages %s all fix the CloudEvent type %q: its events get no verdict", strings.Join(names, ", "), eventType)})
}
