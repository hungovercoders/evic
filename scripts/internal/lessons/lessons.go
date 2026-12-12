// Package lessons reads the runnable blocks out of the course pages: the
// fenced code blocks under website/src/content/docs/learn that a marker
// comment says a reader types. `<!-- learn -->` marks a block to run, and
// `<!-- learn:background <url> -->` one the reader starts in a second
// terminal and leaves running, an `evic serve` say, with the address that
// answers 200 once it is ready. scripts/learncheck runs them all so a
// lesson cannot rot; scripts/tapes and scripts/episodes run the ones a
// recording expects to have happened before it starts.
package lessons

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Dir is where the course pages live, relative to the repository root.
const Dir = "website/src/content/docs/learn"

// Block is one fenced block of a page that a marker speaks for.
type Block struct {
	File string
	Line int    // of the opening fence
	Code string // what is between the fences
	// Wait is set on a background block: the URL that answers 200 once
	// what the block started is ready.
	Wait string
}

// Page finds the one lesson page with that number prefix, "02".
func Page(root, lesson string) (string, error) {
	pages, err := filepath.Glob(filepath.Join(root, Dir, lesson+"-*.md"))
	if err != nil {
		return "", err
	}
	if len(pages) != 1 {
		return "", fmt.Errorf("want one lesson page %s-*.md, found %d", lesson, len(pages))
	}
	return pages[0], nil
}

// Blocks returns the marked blocks of the lesson with that number prefix,
// in page order.
func Blocks(root, lesson string) ([]Block, error) {
	page, err := Page(root, lesson)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(page) //nolint:gosec // a course page, by glob
	if err != nil {
		return nil, err
	}
	return Extract(page, string(data)), nil
}

// Extract finds the marked blocks of a page.
func Extract(file, text string) []Block {
	var blocks []Block
	var pending *Block
	var code []string
	inside := false
	for n, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case inside && strings.HasPrefix(trimmed, "```"):
			pending.Code = strings.Join(code, "\n") + "\n"
			blocks, pending, code, inside = append(blocks, *pending), nil, nil, false
		case inside:
			code = append(code, line)
		case pending != nil && strings.HasPrefix(trimmed, "```"):
			pending.Line, inside = n+1, true
		case trimmed == "<!-- learn -->":
			pending = &Block{File: file}
		case strings.HasPrefix(trimmed, "<!-- learn:background ") && strings.HasSuffix(trimmed, " -->"):
			url := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "<!-- learn:background "), " -->"))
			pending = &Block{File: file, Wait: url}
		case trimmed != "":
			pending = nil // a marker speaks for the block straight after it
		}
	}
	return blocks
}
