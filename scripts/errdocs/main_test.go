package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hungovercoders/evic/internal/cli"
	"github.com/hungovercoders/evic/scripts/internal/gen"
)

func TestErrorsPageIsCurrent(t *testing.T) {
	if err := gen.Sync(map[string]string{Page: Markdown()}, true, "task docs:errors"); err != nil {
		t.Error(err)
	}
}

func TestEveryCodeIsDocumentedOnce(t *testing.T) {
	page := Markdown()
	seen := map[cli.Code]bool{}
	for _, e := range cli.Catalogue {
		if seen[e.Code] {
			t.Errorf("%s is in the catalogue twice", e.Code)
		}
		seen[e.Code] = true
		if e.Title == "" || e.Hint == "" || e.About == "" {
			t.Errorf("%s lacks a title, a hint or an explanation", e.Code)
		}
		if wantExit := 2; strings.HasPrefix(string(e.Code), "E2") {
			if e.Exit != 1 {
				t.Errorf("%s exits %d, want 1: E2xx is a failure", e.Code, e.Exit)
			}
		} else if e.Exit != wantExit {
			t.Errorf("%s exits %d, want 2: E1xx is usage", e.Code, e.Exit)
		}
		if strings.Count(page, "\n## "+string(e.Code)+"\n") != 1 {
			t.Errorf("%s has no section of its own on the page", e.Code)
		}
	}
}

// The binary's links and the site must name one address: website/site.mjs
// builds the site at its defaults, and cli.DocsBase is what an error's
// "docs" field and the skill's cheat sheet point at.
func TestDocsBaseIsTheSite(t *testing.T) {
	src, err := gen.Read("website/site.mjs")
	if err != nil {
		t.Fatal(err)
	}
	site := regexp.MustCompile(`SITE_URL \?\? '([^']+)'`).FindStringSubmatch(src)
	base := regexp.MustCompile(`SITE_BASE \?\? '([^']+)'`).FindStringSubmatch(src)
	if site == nil || base == nil {
		t.Fatal("website/site.mjs no longer states its defaults the way this test reads them")
	}
	if want := strings.TrimRight(site[1]+base[1], "/") + "/"; cli.DocsBase != want {
		t.Errorf("cli.DocsBase is %s, and website/site.mjs builds %s", cli.DocsBase, want)
	}
}
