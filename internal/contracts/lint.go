// Linting: what `evic check` says about a contracts directory. Load stops
// at the first thing wrong, because serving needs every contract or none;
// Lint goes on and reports each, with the line it is on.

package contracts

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// The severities of a finding. An error is something evic would refuse
// or get wrong; a warning is something that is probably a mistake.
const (
	Error   = "error"
	Warning = "warning"
)

// The rules a finding is reported under. The names are stable: a script
// can branch on one.
const (
	RuleUnreadable = "unreadable"        // a document that is not YAML or JSON
	RuleVersion    = "asyncapi-version"  // an AsyncAPI version other than 3
	RuleRef        = "bad-ref"           // a message's $ref that leads nowhere
	RuleSchema     = "bad-schema"        // a payload schema that does not compile
	RuleDuplicate  = "duplicate-message" // two messages of one name
	RuleNoMessages = "no-messages"       // nothing in the directory to check an event against
	RuleNoPayload  = "no-payload"        // a message whose events get no verdict
	RuleExample    = "bad-example"       // an example that breaks its own schema
	RuleBuilt      = "example-needed"    // a schema evic mock cannot build a valid payload from
	RuleAmbiguous  = "ambiguous-type"    // a CloudEvent type that more than one message fixes
)

// Finding is one thing wrong, or probably wrong, with a file.
type Finding struct {
	File     string `json:"file"`
	Line     int    `json:"line,omitempty"`
	Severity string `json:"severity"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
}

// Lint reads dir as Load does and reports everything it finds wrong,
// rather than the first. The set holds the messages that could be used,
// and documents counts the AsyncAPI 3 documents read. The error is the
// directory itself not being readable.
func Lint(dir string) (set *Set, documents int, findings []Finding, err error) {
	set = newSet()
	set.files = newFiles(dir)
	lint := &linter{seen: map[string]bool{}}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".yaml", ".yml", ".json":
			raw, err := os.ReadFile(path) //nolint:gosec // the contracts directory is the user's own
			if err != nil {
				return err
			}
			return set.add(path, raw, lint)
		}
		return nil
	})
	if err != nil {
		return nil, 0, nil, err
	}
	set.byType(lint)
	if len(set.entries) == 0 && !lint.failed() {
		lint.add(Finding{File: dir, Severity: Error, Rule: RuleNoMessages,
			Message: "no AsyncAPI 3 message with a payload: there is nothing to check an event against"})
	}
	sort.SliceStable(lint.findings, func(i, j int) bool {
		a, b := lint.findings[i], lint.findings[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	return set, lint.documents, lint.findings, nil
}

// linter collects findings. A nil linter collects nothing and turns each
// into the error it was given, which is how Load reads.
type linter struct {
	findings  []Finding
	documents int
	tree      *yaml.Node      // the document being read, for line numbers
	seen      map[string]bool // messages already reported as having no payload
}

func (l *linter) add(f Finding) { l.findings = append(l.findings, f) }

func (l *linter) failed() bool {
	for _, f := range l.findings {
		if f.Severity == Error {
			return true
		}
	}
	return false
}

// document starts a new AsyncAPI document.
func (l *linter) document(_ string, raw []byte) {
	if l == nil {
		return
	}
	l.documents++
	l.tree = &yaml.Node{}
	if yaml.Unmarshal(raw, l.tree) != nil {
		l.tree = nil
	}
}

// note records an error at a pointer into the document being read, or
// returns it when nothing is collecting.
func (l *linter) note(path, pointer, rule, message string, err error) error {
	if l == nil {
		return err
	}
	l.add(Finding{File: path, Line: l.line(pointer), Severity: Error, Rule: rule, Message: message})
	return nil
}

// unchecked reports a message with no payload, once however many
// channels refer to it.
func (l *linter) unchecked(path, pointer, name string) {
	if l == nil || l.seen[path+"#"+pointer] {
		return
	}
	l.seen[path+"#"+pointer] = true
	l.add(Finding{File: path, Line: l.line(pointer), Severity: Warning, Rule: RuleNoPayload,
		Message: fmt.Sprintf("message %q has no payload: its events get no verdict", name)})
}

// examples checks a message's examples against its own schema, and when
// it gives none, the payload evic mock would build for it.
func (l *linter) examples(s *Set, path, pointer, name string) {
	if l == nil {
		return
	}
	given := s.entries[name].examples
	for i := range given {
		if valid, problems := s.holds(name, i); valid != nil && !*valid {
			l.add(Finding{File: path, Line: l.line(fmt.Sprintf("%s/examples/%d", pointer, i)), Severity: Error, Rule: RuleExample,
				Message: fmt.Sprintf("example %d of %s breaks its own schema: %s", i+1, name, reason(problems))})
		}
	}
	if len(given) > 0 {
		return
	}
	if valid, problems := s.holds(name, 0); valid != nil && !*valid {
		l.add(Finding{File: path, Line: l.line(pointer), Severity: Warning, Rule: RuleBuilt,
			Message: fmt.Sprintf("the payload evic mock builds for %s breaks its schema (%s): give the message an example", name, reason(problems))})
	}
}

// holds checks the nth payload a message gives, or the one built for
// it, against the message's schema: as a whole CloudEvent when that is
// what the payload describes.
func (s *Set) holds(name string, n int) (*bool, []Problem) {
	data, _ := s.Example(name, n)
	var whole json.RawMessage
	if event, ok := s.CloudEvent(name, n); ok {
		whole, _ = json.Marshal(event)
	}
	return s.ValidateEvent(name, data, whole)
}

func reason(problems []Problem) string {
	if len(problems) == 0 {
		return "it does not hold"
	}
	return problems[0].Path + ": " + problems[0].Message
}

// line finds the line a JSON pointer names in the document being read,
// or the nearest thing above it that exists; 0 when there is no telling.
func (l *linter) line(pointer string) int {
	if l == nil || l.tree == nil || len(l.tree.Content) == 0 {
		return 0
	}
	node := l.tree.Content[0]
	line := node.Line
	for _, part := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		if part == "" {
			break
		}
		part = strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
		next := child(node, part)
		if next == nil {
			break
		}
		node = next.value
		line = next.line
	}
	return line
}

type at struct {
	value *yaml.Node
	line  int
}

// child steps into a mapping by key or a sequence by index. The line is
// the key's, which is where an editor's eye goes.
func child(node *yaml.Node, part string) *at {
	switch node.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == part {
				return &at{value: node.Content[i+1], line: node.Content[i].Line}
			}
		}
	case yaml.SequenceNode:
		var n int
		if _, err := fmt.Sscanf(part, "%d", &n); err == nil && n >= 0 && n < len(node.Content) {
			return &at{value: node.Content[n], line: node.Content[n].Line}
		}
	}
	return nil
}
