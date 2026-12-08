package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hungovercoders/evic/internal/cli"
	"github.com/hungovercoders/evic/scripts/internal/gen"
	"github.com/hungovercoders/evic/skills"
)

func TestCheatsheetReferenceIsCurrent(t *testing.T) {
	out, err := files()
	if err != nil {
		t.Fatal(err)
	}
	if err := gen.Sync(out, true, "task skill"); err != nil {
		t.Error(err)
	}
	if strings.Contains(out[Target], "](cli.md") || strings.Contains(out[Target], "](../") {
		t.Error("a relative link survived: it means nothing once the skill is copied into another project")
	}
}

// A skill is found by its front matter and trusted for its commands: the
// name must be the directory's, the description must say when to use it,
// and every evic command it shows must exist.
func TestSkillFrontMatterAndCommands(t *testing.T) {
	commands := map[string]bool{}
	for _, c := range cli.New().Root.Commands() {
		commands[c.Name()] = true
	}
	for _, name := range skills.Names() {
		files := skills.Files(name)
		md := files["SKILL.md"]
		front, _, ok := strings.Cut(strings.TrimPrefix(md, "---\n"), "\n---\n")
		if !ok || !strings.Contains(front, "name: "+name+"\n") {
			t.Errorf("%s: SKILL.md needs front matter naming it", name)
		}
		description := ""
		for _, line := range strings.Split(front, "\n") {
			if rest, ok := strings.CutPrefix(line, "description: "); ok {
				description = rest
			}
		}
		if len(description) < 80 || len(description) > 1024 {
			t.Errorf("%s: the description must be one line of 80 to 1024 characters, not %d", name, len(description))
		}
		for path, text := range files {
			for _, command := range shown(text) {
				if !commands[command] {
					t.Errorf("%s/%s shows `evic %s`, which is not a command", name, path, command)
				}
			}
		}
	}
}

var (
	reInline = regexp.MustCompile("`evic ([a-z]+)")
	reLine   = regexp.MustCompile(`^evic ([a-z]+)`)
)

// shown lists the evic commands a page shows: in a code span, or at the
// start of a line of a fenced block. Prose that merely begins "evic
// listens" is not a command.
func shown(text string) []string {
	var out []string
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			continue
		}
		if m := reLine.FindStringSubmatch(line); fenced && m != nil {
			out = append(out, m[1])
		}
		for _, m := range reInline.FindAllStringSubmatch(line, -1) {
			out = append(out, m[1])
		}
	}
	return out
}
