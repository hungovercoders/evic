package check

import (
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// ask is the question a request puts to evic: a type, conditions and,
// for a request that has the mock publish, the fields it sets. Any of
// them may still hold a {{variable}}.
type ask struct {
	mock   bool
	typ    string
	where  []string
	fields []string
}

var variable = regexp.MustCompile(`\{\{\s*([A-Za-z_][\w.-]*)\s*\}\}`)

// uses reports whether the question has a variable of one of the names.
func (q ask) uses(names []string) bool {
	texts := append(append([]string{q.typ}, q.where...), q.fields...)
	for _, text := range texts {
		for _, m := range variable.FindAllStringSubmatch(text, -1) {
			for _, name := range names {
				if m[1] == name {
					return true
				}
			}
		}
	}
	return false
}

// fill puts values in place of the variables that have one.
func (q ask) fill(values map[string]string) ask {
	sub := func(text string) string {
		return variable.ReplaceAllStringFunc(text, func(m string) string {
			if v, ok := values[variable.FindStringSubmatch(m)[1]]; ok {
				return v
			}
			return m
		})
	}
	out := ask{mock: q.mock, typ: sub(q.typ)}
	for _, w := range q.where {
		out.where = append(out.where, sub(w))
	}
	for _, f := range q.fields {
		out.fields = append(out.fields, sub(f))
	}
	return out
}

// request is one request to evic's API in a .http file.
type request struct {
	file    string
	line    int // of the request line
	phrases []string
	ask     ask
}

var (
	directive   = regexp.MustCompile(`^\s*(?:#|//)\s*@step\s+(.+?)\s*$`)
	requestLine = regexp.MustCompile(`^(?:([A-Z]+)\s+)?(\S+)(?:\s+HTTP/\S+)?\s*$`)
)

// httpRequests reads the requests to /v1/events, /v1/events/search and
// POST /v1/mock out of a .http file. It reads only what it needs of the
// format: ### between requests, # @step before the request line, a URL
// that may go on over lines starting ? or &, and a JSON body after the
// first blank line.
func httpRequests(file, text string) []request {
	var out []request
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for start := 0; start < len(lines); {
		end := start + 1
		for end < len(lines) && !strings.HasPrefix(lines[end], "###") {
			end++
		}
		if r, ok := httpRequest(file, lines[start:end], start+1); ok {
			out = append(out, r)
		}
		start = end
	}
	return out
}

func httpRequest(file string, block []string, first int) (request, bool) {
	r := request{file: file}
	i := r.lead(block)
	if i == len(block) {
		return r, false
	}
	m := requestLine.FindStringSubmatch(strings.TrimSpace(block[i]))
	if m == nil {
		return r, false
	}
	method, target := m[1], m[2]
	r.line = first + i
	for i++; i < len(block); i++ {
		more := strings.TrimSpace(block[i])
		if !strings.HasPrefix(more, "?") && !strings.HasPrefix(more, "&") {
			break
		}
		target += more
	}
	path, query, _ := strings.Cut(target, "?")
	switch {
	case strings.HasSuffix(path, "/v1/events"), strings.HasSuffix(path, "/v1/events/search"):
	case strings.HasSuffix(path, "/v1/mock") && method == "POST":
		r.ask.mock = true
	default:
		return r, false
	}
	r.ask.query(query)
	for ; i < len(block) && strings.TrimSpace(block[i]) != ""; i++ { // headers
	}
	r.ask.body(strings.Join(block[i:], "\n"))
	return r, true
}

// lead reads what comes before the request line, keeping the step
// phrases, and returns where that line is.
func (r *request) lead(block []string) int {
	for i, raw := range block {
		line := strings.TrimSpace(raw)
		if m := directive.FindStringSubmatch(line); m != nil {
			r.phrases = append(r.phrases, m[1])
		}
		if line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "//") && !strings.HasPrefix(line, "@") {
			return i
		}
	}
	return len(block)
}

// query reads the question out of a query string.
func (q *ask) query(text string) {
	for _, pair := range strings.Split(text, "&") {
		key, value, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(value); err == nil {
			value = decoded
		}
		switch key {
		case "type":
			q.typ = value
		case "where":
			q.where = append(q.where, value)
		}
	}
}

// body reads the question out of a JSON body, when there is one that
// parses: a variable outside a string makes a body that is not JSON
// until it runs, and that is left alone.
func (q *ask) body(text string) {
	var body struct {
		Type  string         `json:"type"`
		Where []string       `json:"where"`
		Data  map[string]any `json:"data"`
	}
	if json.Unmarshal([]byte(text), &body) != nil {
		return
	}
	if body.Type != "" {
		q.typ = body.Type
	}
	if q.mock {
		for key := range body.Data {
			q.fields = append(q.fields, key)
		}
		sort.Strings(q.fields)
		return
	}
	q.where = append(q.where, body.Where...)
}

// step is one step of a feature: the line without its keyword.
type step struct {
	file string
	line int
	text string
}

// featureSteps reads the steps out of a .feature file: the lines that
// start Given, When, Then, And, But or *.
func featureSteps(file, text string) []step {
	var out []step
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		word, rest, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		switch word {
		case "Given", "When", "Then", "And", "But", "*":
			out = append(out, step{file: file, line: i + 1, text: strings.TrimSpace(rest)})
		}
	}
	return out
}

// phrase is a # @step phrase as a pattern. apic documents the rule: each
// {name} stands for a double-quoted string or a bare word, and "{name}"
// for quoted text only.
type phrase struct {
	params []string
	re     *regexp.Regexp
}

var param = regexp.MustCompile(`\{([A-Za-z_][\w.-]*)\}`)

func parsePhrase(text string) (phrase, bool) {
	var p phrase
	pattern, last := "^", 0
	for _, m := range param.FindAllStringSubmatchIndex(text, -1) {
		pattern += regexp.QuoteMeta(text[last:m[0]])
		p.params = append(p.params, text[m[2]:m[3]])
		if m[0] > 0 && text[m[0]-1] == '"' && m[1] < len(text) && text[m[1]] == '"' {
			pattern += `([^"]*)`
		} else {
			pattern += `("[^"]*"|\S+)`
		}
		last = m[1]
	}
	re, err := regexp.Compile(pattern + regexp.QuoteMeta(text[last:]) + "$")
	if err != nil {
		return p, false
	}
	p.re = re
	return p, true
}

// match reads a step against the phrase and returns each parameter's
// value, without the quotes it was written in.
func (p phrase) match(text string) (map[string]string, bool) {
	m := p.re.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	values := map[string]string{}
	for i, name := range p.params {
		v := m[i+1]
		if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
			v = v[1 : len(v)-1]
		}
		values[name] = v
	}
	return values, true
}
