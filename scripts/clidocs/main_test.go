package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hungovercoders/evic/internal/cli"
	"github.com/hungovercoders/evic/scripts/internal/gen"
)

func TestReferenceIsCurrent(t *testing.T) {
	page, err := Updated()
	if err != nil {
		t.Fatal(err)
	}
	if err := gen.Sync(map[string]string{Page: page}, true, "task docs:cli"); err != nil {
		t.Error(err)
	}
}

// Every command has a hand-written section above the generated one, and
// a man page.
func TestEveryCommandIsDocumented(t *testing.T) {
	page, err := gen.Read(Page)
	if err != nil {
		t.Fatal(err)
	}
	written, _, _ := strings.Cut(page, Begin)
	root := cli.New().Root
	man := Man(root)
	for _, c := range commands(root)[1:] {
		// A subcommand is covered in its parent's section.
		if c.Parent() == root && !strings.Contains(written, "\n## `"+c.CommandPath()) {
			t.Errorf("docs/cli.md has no section for `%s`", c.CommandPath())
		}
		name := strings.ReplaceAll(c.CommandPath(), " ", "-") + ".1"
		if !strings.Contains(man[name], ".SH SYNOPSIS") {
			t.Errorf("no man page %s", name)
		}
	}
	if !strings.Contains(man["evic-serve.1"], `\-\-bus`) {
		t.Error("the man pages are not escaped as roff")
	}
}

// The Homebrew cask names each man page it installs, so a new command
// needs a line under manpages: in .goreleaser.yaml or brew install fails
// on a file the archive does not have.
func TestCaskListsEveryManPage(t *testing.T) {
	cfg, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^      - man/(\S+)$`).FindAllStringSubmatch(string(cfg), -1) {
		listed[m[1]] = true
	}
	pages := Man(cli.New().Root)
	for name := range pages {
		if !listed[name] {
			t.Errorf(".goreleaser.yaml homebrew_casks.manpages lacks man/%s", name)
		}
	}
	for name := range listed {
		if _, ok := pages[name]; !ok {
			t.Errorf(".goreleaser.yaml homebrew_casks.manpages lists man/%s, which no command produces", name)
		}
	}
}
