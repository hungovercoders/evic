// Command skilldocs writes skills/evic/references/cheatsheet.md from
// the site's cheatsheet.md, the one page an agent needs beside SKILL.md. The
// skill is copied into other projects, where the docs' relative links
// mean nothing, so each becomes a link to the published page. Run it
// with `task skill`; a test fails when the copy is stale.
package main

import (
	"flag"
	"log"
	"regexp"

	"github.com/hungovercoders/evic/internal/cli"
	"github.com/hungovercoders/evic/scripts/internal/gen"
)

// Source and Target are relative to the repository root.
const (
	Source = "website/src/content/docs/cheatsheet.md"
	Target = "skills/evic/references/cheatsheet.md"
)

var (
	reDocLink = regexp.MustCompile(`\]\(([a-z0-9-]+)\.md(#[^)]*)?\)`)
	reTitle   = regexp.MustCompile(`(?s)\A---\ntitle: ([^\n]+)\n.*?\n---\n`)
)

// Render turns the cheat sheet into the skill's reference: a notice that
// it is generated, and every relative link made absolute.
func Render(cheatsheet string) string {
	body := reDocLink.ReplaceAllString(cheatsheet, "]("+cli.DocsBase+"$1/$2)")
	// The page's title is in its front matter; the skill's copy is plain
	// Markdown, so it becomes a heading.
	title, rest := "# Cheat sheet", body
	if m := reTitle.FindStringSubmatch(body); m != nil {
		title, rest = "# "+m[1], body[len(m[0]):]
	}
	return title + "\n\n<!-- Generated from " + Source + " by scripts/skilldocs (`task skill`); edit that page, not this file. -->\n" + rest
}

func files() (map[string]string, error) {
	src, err := gen.Read(Source)
	if err != nil {
		return nil, err
	}
	return map[string]string{Target: Render(src)}, nil
}

func main() {
	check := flag.Bool("check", false, "fail if the reference is stale instead of writing it")
	flag.Parse()
	out, err := files()
	if err == nil {
		err = gen.Sync(out, *check, "task skill")
	}
	if err != nil {
		log.Fatal(err)
	}
}
