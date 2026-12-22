package main

import (
	"strings"
	"testing"

	"github.com/hungovercoders/evic/scripts/internal/gen"
)

// TestChangelogPageIsCurrent and the pins with it: every generated file
// is what the changelog and the published release make it.
func TestChangelogPageIsCurrent(t *testing.T) {
	files := current(t)
	if err := gen.Sync(map[string]string{Page: files[Page]}, true, "task docs:changelog"); err != nil {
		t.Error(err)
	}
}

func TestPinsNameThePublishedRelease(t *testing.T) {
	files := current(t)
	delete(files, Page)
	if err := gen.Sync(files, true, "task docs:changelog"); err != nil {
		t.Error(err)
	}
}

func current(t *testing.T) map[string]string {
	t.Helper()
	changelog, err := gen.Read(Source)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := gen.Read(Released)
	if err != nil {
		t.Fatal(err)
	}
	files, err := Files(changelog, strings.TrimSpace(recorded))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

const sample = "# Changelog\r\n\r\nNewest first.\r\n\r\n## Unreleased\r\n\r\n- A thing.\r\n\r\n" +
	"## 0.2.0 - 2027-01-15\r\n\r\n- The second.\r\n\r\n## [0.2.0-rc.1] - 2027-01-10\r\n\r\n- A candidate.\r\n\r\n" +
	"## 0.1.0 - 2026-12-20\r\n\r\n- The first.\r\n"

func TestRenderKeepsWhatIsPublished(t *testing.T) {
	for published, want := range map[string]string{
		"0.1.0":      "Newest first.\n\n## 0.1.0 - 2026-12-20\n\n- The first.\n",
		"0.2.0-rc.1": "Newest first.\n\n## [0.2.0-rc.1] - 2027-01-10\n\n- A candidate.\n\n## 0.1.0 - 2026-12-20\n\n- The first.\n",
		"0.2.0":      "Newest first.\n\n## 0.2.0 - 2027-01-15\n\n- The second.\n\n## [0.2.0-rc.1] - 2027-01-10\n\n- A candidate.\n\n## 0.1.0 - 2026-12-20\n\n- The first.\n",
	} {
		page, err := render(sample, published)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(page, "---\ntitle: Changelog\n") || strings.Contains(page, "# Changelog") ||
			strings.Contains(page, "Unreleased") || !strings.HasSuffix(page, "-->\n\n"+want) {
			t.Errorf("published %s, the page:\n%s", published, page)
		}
	}
	if _, err := render("Newest first.\n", "0.1.0"); err == nil {
		t.Error("a changelog with no heading was rendered")
	}
}

func TestStablePassesOverPrereleasesAndWhatIsNotOut(t *testing.T) {
	for published, want := range map[string]string{"0.1.0": "0.1.0", "0.2.0-rc.1": "0.1.0", "0.2.0": "0.2.0", "0.0.9": ""} {
		if got := Stable(sample, published); got != want {
			t.Errorf("Stable(published %s) = %q, want %q", published, got, want)
		}
	}
	if got := Stable("Text that names ## 9.9.9 - 2027-01-01 inside a line.\n\n## [1.2.10] - 2027-03-01\n\n## 1.2.9 - 2027-02-01\n", "1.2.10"); got != "1.2.10" {
		t.Errorf("Stable = %q, want 1.2.10", got)
	}
}

func TestPublish(t *testing.T) {
	if got, err := Publish(sample, "0.1.0", "v0.2.0"); err != nil || got != "0.2.0" {
		t.Errorf("publishing v0.2.0: %q, %v", got, err)
	}
	if got, err := Publish(sample, "0.2.0", "v0.2.0"); err != nil || got != "0.2.0" {
		t.Errorf("publishing v0.2.0 again: %q, %v", got, err)
	}
	if _, err := Publish(sample, "0.2.0", "v0.1.0"); err == nil || !strings.Contains(err.Error(), "older") {
		t.Errorf("publishing an older release: %v", err)
	}
	if _, err := Publish(sample, "0.2.0", "v0.3.0"); err == nil || !strings.Contains(err.Error(), "no dated section") {
		t.Errorf("publishing a release the changelog does not have: %v", err)
	}
	if _, err := Publish(sample, "0.1.0", "v0.2.0-rc.1"); err == nil || !strings.Contains(err.Error(), "prerelease") {
		t.Errorf("publishing a prerelease: %v", err)
	}
	if _, err := Files(sample, "0.3.0"); err == nil {
		t.Error("a record the changelog does not have was accepted")
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0}, {"0.1.9", "0.1.10", -1}, {"1.0.0", "0.9.9", 1},
		{"0.2.0-rc.1", "0.2.0", -1}, {"0.2.0", "0.2.0-rc.1", 1}, {"0.2.0-rc.1", "0.2.0-rc.2", -1}, {"0.2.0-rc.1", "0.1.0", 1},
	} {
		if got := compare(c.a, c.b); (got < 0) != (c.want < 0) || (got > 0) != (c.want > 0) {
			t.Errorf("compare(%s, %s) = %d, want sign of %d", c.a, c.b, got, c.want)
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
