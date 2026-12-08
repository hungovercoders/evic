// Command skilldocs writes skills/evic/references/cheatsheet.md from
// docs/cheatsheet.md, the one page an agent needs beside SKILL.md. The
// skill is copied into other projects, where the docs' relative links
// mean nothing, so each becomes a link to the published page. Run it
// with `task skill`; a test fails when the copy is stale.
package main

import (
	"flag"
	"log"
	"regexp"
	"strings"

	"github.com/hungovercoders/evic/internal/cli"
	"github.com/hungovercoders/evic/scripts/internal/gen"
)

// Source and Target are relative to the repository root.
const (
	Source = "docs/cheatsheet.md"
	Target = "skills/evic/references/cheatsheet.md"
)

var (
	reDocLink  = regexp.MustCompile(`\]\(([a-z0-9-]+\.md)(#[^)]*)?\)`)
	reRepoLink = regexp.MustCompile(`\]\(\.\./([^)]+)\)`)
)

// Render turns the cheat sheet into the skill's reference: a notice that
// it is generated, and every relative link made absolute.
func Render(cheatsheet string) string {
	body := reDocLink.ReplaceAllString(cheatsheet, "]("+cli.DocsBase+"$1$2)")
	body = reRepoLink.ReplaceAllString(body, "]("+cli.RepoURL+"/tree/main/$1)")
	title, rest, _ := strings.Cut(body, "\n")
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
