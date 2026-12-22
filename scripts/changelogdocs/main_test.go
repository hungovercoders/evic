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

func TestRenderDropsTheHeadingAndWhatIsUnreleased(t *testing.T) {
	page, err := render("# Changelog\r\n\r\nNewest first.\r\n\r\n## Unreleased\r\n\r\n- A thing.\r\n\r\n## 0.1.0 - 2026-12-20\r\n\r\n- The first.\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(page, "---\ntitle: Changelog\n") || strings.Contains(page, "# Changelog") ||
		!strings.HasSuffix(page, "-->\n\nNewest first.\n\n## 0.1.0 - 2026-12-20\n\n- The first.\n") {
		t.Errorf("the page:\n%s", page)
	}
	for raw, want := range map[string]string{
		"# Changelog\n\nNewest first.\n\n## [Unreleased]\n\n- A thing.\n": "Newest first.\n",
		"# Changelog\n\nNewest first.\n\n## 0.1.0 - 2026-12-20\n":         "Newest first.\n\n## 0.1.0 - 2026-12-20\n",
	} {
		if page, err := render(raw); err != nil || !strings.HasSuffix(page, "-->\n\n"+want) {
			t.Errorf("render(%q) = %q, %v", raw, page, err)
		}
	}
	if _, err := render("Newest first.\n"); err == nil {
		t.Error("a changelog with no heading was rendered")
	}
}

func TestPinsNameTheNewestRelease(t *testing.T) {
	files, err := Pinned()
	if err != nil {
		t.Fatal(err)
	}
	if err := gen.Sync(files, true, "task docs:changelog"); err != nil {
		t.Error(err)
	}
}

func TestNewestPassesOverUnreleasedAndPrereleases(t *testing.T) {
	for changelog, want := range map[string]string{
		"# Changelog\n\n## Unreleased\n\n- A thing.\n":                                                  "",
		"## Unreleased\n\n## 0.2.0\n\n## 0.1.0 - 2026-12-20\n":                                          "0.1.0",
		"## Unreleased\n\n## 0.2.0-rc.1 - 2027-01-10\n\n## 0.1.0 - 2026-12-20\n":                        "0.1.0",
		"## Unreleased\r\n\r\n## [1.2.10] - 2027-03-01\r\n\r\n## 1.2.9 - 2027-02-01\r\n":                "1.2.10",
		"Text that names ## 9.9.9 - 2027-01-01 inside a line.\n\n## 0.3.0 - 2027-02-01\n\n- A thing.\n": "0.3.0",
	} {
		if got := Newest(changelog); got != want {
			t.Errorf("Newest(%q) = %q, want %q", changelog, got, want)
		}
	}
}

func TestRepin(t *testing.T) {
	pin := Pin{File: "a.md", Text: "evic_{v}_linux"}
	got, err := repin("curl evic_0.1.0_linux and evic_0.2.0-rc.1_linux, not evic_0.1.0_darwin\n", pin, "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if want := "curl evic_0.2.0_linux and evic_0.2.0_linux, not evic_0.1.0_darwin\n"; got != want {
		t.Errorf("repinned to %q, want %q", got, want)
	}
	if got, err := repin("evic_0.1.0_linux\n", pin, ""); err != nil || got != "evic_0.1.0_linux\n" {
		t.Errorf("with no release: %q, %v", got, err)
	}
	if _, err := repin("the example was reworded\n", pin, "0.2.0"); err == nil || !strings.Contains(err.Error(), "a.md") {
		t.Errorf("a pin that is gone: %v", err)
	}
	if _, err := repin("x", Pin{File: "a.md", Text: "no version"}, "0.2.0"); err == nil {
		t.Error("a pin with no {v} was accepted")
	}
}
