// Package filter is the `where` syntax of the HTTP API: `<path>:<value>`,
// an equality test on one field of an event. The syntax is part of the
// contract in website/src/content/docs/http-api.md, and the contract tests pin it.
package filter

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Subject is the event a condition is tested against.
type Subject struct {
	ID, Type, Source, Time string
	// Data is the payload decoded with json.Number for numbers.
	Data any
}

// Cond is one parsed `where` condition.
type Cond struct {
	root  string
	path  []segment
	value string
	// exact is set by a quoted value: only a JSON string equal to it
	// matches.
	exact bool
}

type segment struct {
	key     string
	index   int
	isIndex bool
}

// Parse reads `<path>:<value>`. The path ends at the first colon outside
// brackets and everything after it is the value, colons included.
func Parse(s string) (Cond, error) {
	p := parser{in: s}
	c, err := p.cond()
	if err != nil {
		return Cond{}, fmt.Errorf("%q: %w", s, err)
	}
	return c, nil
}

type parser struct {
	in  string
	pos int
}

func (p *parser) cond() (Cond, error) {
	var c Cond
	c.root = p.until(".[:")
	switch c.root {
	case "id", "type", "source", "time", "data":
	case "detail":
		c.root = "data" // the EventBridge name for the payload
	case "":
		return c, fmt.Errorf("expected <path>:<value>")
	default:
		return c, fmt.Errorf("unknown field %q: a path starts with id, type, source, time or data", c.root)
	}
	for {
		if p.pos >= len(p.in) {
			return c, fmt.Errorf("expected <path>:<value>, and there is no colon")
		}
		switch p.in[p.pos] {
		case ':':
			if c.root != "data" && len(c.path) > 0 {
				return c, fmt.Errorf("%s is a plain value with nothing beneath it", c.root)
			}
			return c, p.setValue(&c)
		case '.':
			p.pos++
			key := p.until(".[:")
			if key == "" {
				return c, fmt.Errorf("empty key at offset %d", p.pos)
			}
			c.path = append(c.path, segment{key: key})
		case '[':
			seg, err := p.bracket()
			if err != nil {
				return c, err
			}
			c.path = append(c.path, seg)
		default:
			// Only a ] leaves the parser anywhere else.
			return c, fmt.Errorf("expected ., [ or : at offset %d", p.pos)
		}
	}
}

// until reads up to, not including, the first of the stop characters.
func (p *parser) until(stops string) string {
	start := p.pos
	for p.pos < len(p.in) && !strings.ContainsRune(stops, rune(p.in[p.pos])) {
		p.pos++
	}
	return p.in[start:p.pos]
}

// bracket reads [3], [-1] or ["a key"].
func (p *parser) bracket() (segment, error) {
	p.pos++ // [
	if p.pos < len(p.in) && p.in[p.pos] == '"' {
		end := p.pos + 1
		for end < len(p.in) && p.in[end] != '"' {
			if p.in[end] == '\\' {
				end++
			}
			end++
		}
		var key string
		if end >= len(p.in) || json.Unmarshal([]byte(p.in[p.pos:end+1]), &key) != nil {
			return segment{}, fmt.Errorf("unfinished quoted key at offset %d", p.pos)
		}
		p.pos = end + 1
		if p.pos >= len(p.in) || p.in[p.pos] != ']' {
			return segment{}, fmt.Errorf("expected ] at offset %d", p.pos)
		}
		p.pos++
		return segment{key: key}, nil
	}
	digits := p.until("]")
	n, err := strconv.Atoi(digits)
	if err != nil || p.pos >= len(p.in) {
		return segment{}, fmt.Errorf("expected [<index>] or [\"<key>\"], got [%s", digits)
	}
	p.pos++
	return segment{index: n, isIndex: true}, nil
}

func (p *parser) setValue(c *Cond) error {
	v := p.in[p.pos+1:]
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		if err := json.Unmarshal([]byte(v), &c.value); err != nil {
			return fmt.Errorf("the quoted value is not a JSON string")
		}
		c.exact = true
		return nil
	}
	c.value = v
	return nil
}

// Match reports whether the event satisfies the condition. A missing
// path, an object or an array never matches.
func (c Cond) Match(s Subject) bool {
	var target any
	switch c.root {
	case "id":
		target = s.ID
	case "type":
		target = s.Type
	case "source":
		target = s.Source
	case "time":
		target = s.Time
	default:
		var ok bool
		if target, ok = walk(s.Data, c.path); !ok {
			return false
		}
	}
	return c.equal(target)
}

func walk(v any, path []segment) (any, bool) {
	for _, seg := range path {
		switch node := v.(type) {
		case map[string]any:
			if seg.isIndex {
				return nil, false
			}
			next, ok := node[seg.key]
			if !ok {
				return nil, false
			}
			v = next
		case []any:
			i := seg.index
			if !seg.isIndex {
				return nil, false
			}
			if i < 0 {
				i += len(node)
			}
			if i < 0 || i >= len(node) {
				return nil, false
			}
			v = node[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func (c Cond) equal(target any) bool {
	switch t := target.(type) {
	case string:
		return t == c.value
	case json.Number:
		return !c.exact && sameNumber(t.String(), c.value)
	case bool:
		return !c.exact && strconv.FormatBool(t) == c.value
	case nil:
		return !c.exact && c.value == "null"
	}
	return false
}

// sameNumber compares two decimal numbers by value, so 10 matches 10.0
// and 1e1. Integers and plain decimals compare exactly; anything with an
// exponent goes through float64.
func sameNumber(a, b string) bool {
	if a == b {
		return true
	}
	if plain(a) && plain(b) {
		x, ok1 := new(big.Rat).SetString(a)
		y, ok2 := new(big.Rat).SetString(b)
		return ok1 && ok2 && x.Cmp(y) == 0
	}
	x, err1 := strconv.ParseFloat(a, 64)
	y, err2 := strconv.ParseFloat(b, 64)
	return err1 == nil && err2 == nil && x == y
}

// plain reports a short number of digits, a sign and a point only: what
// big.Rat can read without expanding an exponent.
func plain(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' && r != '-' && r != '+' {
			return false
		}
	}
	return true
}

// Step is one step of a path beneath data: a key, or an index into an
// array.
type Step struct {
	Key     string
	Index   int
	IsIndex bool
}

// Field is what a condition tests: its root (id, type, source, time or
// data) and, beneath data, each step of the path. It is for a tool that
// reads conditions without an event to match them against.
func (c Cond) Field() (root string, steps []Step) {
	for _, seg := range c.path {
		steps = append(steps, Step{Key: seg.key, Index: seg.index, IsIndex: seg.isIndex})
	}
	return c.root, steps
}
