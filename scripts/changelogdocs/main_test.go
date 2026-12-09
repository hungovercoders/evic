package main

import (
	"strings"
	"testing"

	"github.com/hungovercoders/evic/scripts/internal/gen"
)

func TestChangelogPageIsCurrent(t *testing.T) {
	page, err := Markdown()
	if err != nil {
		t.Fatal(err)
	}
	if err := gen.Sync(map[string]string{Page: page}, true, "task docs:changelog"); err != nil {
		t.Error(err)
	}
}

func TestRenderDropsTheHeadingAndKeepsTheRest(t *testing.T) {
	page, err := render("# Changelog\r\n\r\nNewest first.\r\n\r\n## Unreleased\r\n\r\n- A thing.\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(page, "---\ntitle: Changelog\n") || strings.Contains(page, "# Changelog") ||
		!strings.HasSuffix(page, "-->\n\nNewest first.\n\n## Unreleased\n\n- A thing.\n") {
		t.Errorf("the page:\n%s", page)
	}
	if _, err := render("Newest first.\n"); err == nil {
		t.Error("a changelog with no heading was rendered")
	}
}
