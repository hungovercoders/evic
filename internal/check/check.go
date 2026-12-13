// Package check reads the questions a project asks of evic before any of
// them is asked: the requests to evic's API in its .http files, and the
// steps of its features that fill them in. A type no contract has a
// message for, or a field no message declares, is a question that can
// only ever be answered "nothing", which a test waiting for an event
// reports as a timeout and a test that none arrives reports as a pass.
//
// The .http and .feature readers are evic's own, written from what apic
// documents of the two formats; nothing here imports apic or runs it.
package check

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/filter"
)

// The rules a finding about a project is reported under.
const (
	RuleWhere = "bad-where"     // a condition evic would refuse
	RuleType  = "unknown-type"  // a type no contract has a message for
	RuleField = "unknown-field" // a field no message declares
)

// Result is what was read of a project and what was found.
type Result struct {
	Requests int // requests to evic's API in the .http files
	Steps    int // feature steps that run one of them
	Findings []contracts.Finding
}

// Project reads every .http and .feature file under dir and checks what
// they ask of evic against the contracts. Directories whose names start
// with a dot, and node_modules, are not entered.
func Project(dir string, set *contracts.Set) (Result, error) {
	var requests []request
	var steps []step
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != dir && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".http" && ext != ".rest" && ext != ".feature" {
			return nil
		}
		raw, err := os.ReadFile(path) //nolint:gosec // the project is the user's own
		if err != nil {
			return err
		}
		if ext == ".feature" {
			steps = append(steps, featureSteps(path, string(raw))...)
		} else {
			requests = append(requests, httpRequests(path, string(raw))...)
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	c := checker{set: set, seen: map[contracts.Finding]bool{}}
	res := Result{Requests: len(requests)}
	for _, r := range requests {
		res.Steps += c.request(r, steps)
	}
	sort.SliceStable(c.findings, func(i, j int) bool {
		a, b := c.findings[i], c.findings[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	res.Findings = c.findings
	return res, nil
}

type checker struct {
	set      *contracts.Set
	findings []contracts.Finding
	seen     map[contracts.Finding]bool
}

func (c *checker) add(file string, line int, severity, rule, message string) {
	f := contracts.Finding{File: file, Line: line, Severity: severity, Rule: rule, Message: message}
	if !c.seen[f] {
		c.seen[f] = true
		c.findings = append(c.findings, f)
	}
}

// request checks one request, and reports how many feature steps run it.
// A request whose question is filled in by its step phrase is checked
// once for each step that uses the phrase, at the step; any other is
// checked as it is written.
func (c *checker) request(r request, steps []step) int {
	matched, filled := 0, false
	for _, text := range r.phrases {
		p, ok := parsePhrase(text)
		if !ok {
			continue
		}
		filled = filled || r.ask.uses(p.params)
		for _, s := range steps {
			values, ok := p.match(s.text)
			if !ok {
				continue
			}
			matched++
			if r.ask.uses(p.params) {
				c.ask(r.ask.fill(values), s.file, s.line)
			}
		}
	}
	if !filled {
		c.ask(r.ask, r.file, r.line)
	}
	return matched
}

// ask checks one question: its type, its conditions and, for a request
// to the mock, the fields it sets.
func (c *checker) ask(q ask, file string, line int) {
	known := c.typ(q, file, line)
	for _, where := range q.where {
		cond, err := filter.Parse(where)
		if err != nil {
			if !templated(where) {
				c.add(file, line, contracts.Error, RuleWhere, "where "+err.Error()+": evic answers 400 bad-where")
			}
			continue
		}
		root, steps := cond.Field()
		if root == "data" {
			c.field(q.typ, known, steps, file, line)
		}
	}
	for _, key := range q.fields {
		c.field(q.typ, known, []filter.Step{{Key: key}}, file, line)
	}
}

// typ checks the question's type and reports whether a contract has it.
func (c *checker) typ(q ask, file string, line int) bool {
	if q.typ == "" || templated(q.typ) || len(c.set.Types()) == 0 {
		return false
	}
	if c.set.Knows(q.typ) {
		return true
	}
	message := fmt.Sprintf("no contract has a message named %q%s", q.typ, suggest(q.typ, c.set.Types()))
	if q.mock {
		c.add(file, line, contracts.Error, RuleType, message+": evic mock answers 400 bad-type")
	} else {
		c.add(file, line, contracts.Warning, RuleType, message+": nothing can match")
	}
	return false
}

// field checks a path beneath data against the type's message, or, when
// the question names no type, against every message.
func (c *checker) field(typ string, known bool, steps []filter.Step, file string, line int) {
	path := make([]contracts.Step, len(steps))
	shown := "data"
	for i, s := range steps {
		if templated(s.Key) {
			return
		}
		path[i] = contracts.Step{Key: s.Key, Index: s.IsIndex}
		if s.IsIndex {
			shown += fmt.Sprintf("[%d]", s.Index)
		} else {
			shown += "." + s.Key
		}
	}
	last := ""
	if n := len(steps); n > 0 && !steps[n-1].IsIndex {
		last = steps[n-1].Key
	}
	if known {
		if answer, near := c.set.Declares(typ, path); answer == contracts.Undeclared {
			c.add(file, line, contracts.Warning, RuleField,
				fmt.Sprintf("%s declares no %s%s", typ, shown, suggest(last, near)))
		}
		return
	}
	if typ != "" && !templated(typ) {
		return // a type no contract covers: already said, or nothing to say
	}
	var near []string
	for _, t := range c.set.Types() {
		answer, n := c.set.Declares(t, path)
		if answer != contracts.Undeclared {
			return
		}
		near = append(near, n...)
	}
	if len(c.set.Types()) > 0 {
		c.add(file, line, contracts.Warning, RuleField,
			fmt.Sprintf("no message in the contracts declares %s%s", shown, suggest(last, near)))
	}
}

// templated reports text that still has a variable to be filled in when
// the request runs: apic's {{name}}, or a scenario outline's <name>.
func templated(s string) bool {
	if strings.Contains(s, "{{") {
		return true
	}
	open := strings.Index(s, "<")
	return open >= 0 && strings.Contains(s[open:], ">")
}

// suggest offers the candidate nearest to a name, when one is close.
func suggest(name string, candidates []string) string {
	if name == "" {
		return ""
	}
	best, bestAt := "", 3
	for _, c := range candidates {
		d := distance(strings.ToLower(name), strings.ToLower(c))
		if d < bestAt && d*3 <= len(name) {
			best, bestAt = c, d
		}
	}
	if best == "" {
		return ""
	}
	return " (did you mean " + best + "?)"
}

// distance is the number of single-character edits between two words.
func distance(a, b string) int {
	x, y := []rune(a), []rune(b)
	prev := make([]int, len(y)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(x); i++ {
		cur := make([]int, len(y)+1)
		cur[0] = i
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(y)]
}
