package record

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hungovercoders/evic/scripts/internal/lessons"
)

// A step's code is its snippet, or its blocks in order with the
// substitution applied across them; a block the lesson lacks or a
// substitution that matches nothing is an error. A background block
// carries its address, and must be a step of its own.
func TestStepCode(t *testing.T) {
	blocks := []lessons.Block{{Code: "one\n"}, {Code: "two\nrm it\n"}, {Code: "evic serve\n", Wait: "http://x/health"}}
	if got, wait, _ := (Step{Sh: "echo hi", Wait: "http://y"}).Code(nil); got != "echo hi\n" || wait != "http://y" {
		t.Errorf("snippet = %q, %q", got, wait)
	}
	got, wait, err := (Step{Lesson: "01", Blocks: []int{1, 2}, Replace: [2]string{"rm it\n", ""}}).Code(blocks)
	if err != nil || got != "one\ntwo\n" || wait != "" {
		t.Errorf("blocks with substitution = %q, %q, %v", got, wait, err)
	}
	if got, wait, err := (Step{Lesson: "01", Blocks: []int{3}}).Code(blocks); err != nil || got != "evic serve\n" || wait != "http://x/health" {
		t.Errorf("background block = %q, %q, %v", got, wait, err)
	}
	if _, _, err := (Step{Lesson: "01", Blocks: []int{1, 3}}).Code(blocks); err == nil || !strings.Contains(err.Error(), "step of its own") {
		t.Errorf("background block among others: %v", err)
	}
	if _, _, err := (Step{Lesson: "01", Blocks: []int{4}}).Code(blocks); err == nil || !strings.Contains(err.Error(), "no block 4") {
		t.Errorf("missing block: %v", err)
	}
	if _, _, err := (Step{Lesson: "01", Blocks: []int{1}, Replace: [2]string{"rm it\n", ""}}).Code(blocks); err == nil || !strings.Contains(err.Error(), "nothing to replace") {
		t.Errorf("substitution matching nothing: %v", err)
	}
}

// A snippet runs in the scratch directory, and one left running is
// stopped by what Run returns.
func TestStepRun(t *testing.T) {
	work := t.TempDir()
	stop, err := (Step{Sh: "echo hi > out.txt"}).Run(".", work, os.Environ())
	if err != nil || stop != nil {
		t.Fatalf("snippet: %v, stop %v", err, stop != nil)
	}
	if _, err := os.Stat(filepath.Join(work, "out.txt")); err != nil {
		t.Errorf("the snippet did not run in the scratch directory: %v", err)
	}
	if _, err := (Step{Sh: "exit 3"}).Run(".", work, os.Environ()); err == nil {
		t.Error("a failing snippet passed")
	}
}

// The recording environment carries none of the machine's evic settings,
// proxies or colour switches, and sets its own PATH and HOME, with the
// apic that APIC names after evic.
func TestEnvironment(t *testing.T) {
	for _, kv := range []string{"EVIC_URL=http://elsewhere", "evic_url=x", "HTTPS_PROXY=http://p", "no_proxy=*", "NO_COLOR=1", "KEEP_ME=1", "APIC=/opt/apic/apic"} {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	keys := map[string]string{}
	for _, kv := range Environment("/bin-dir", "/work-dir") {
		k, v, _ := strings.Cut(kv, "=")
		keys[k] = v
	}
	for _, gone := range []string{"EVIC_URL", "evic_url", "HTTPS_PROXY", "no_proxy", "NO_COLOR"} {
		if _, ok := keys[gone]; ok {
			t.Errorf("environment still has %s", gone)
		}
	}
	for k, want := range map[string]string{"KEEP_ME": "1", "HOME": filepath.Join("/work-dir", "home"), "TZ": "UTC"} {
		if keys[k] != want {
			t.Errorf("environment has %s=%q, want %q", k, keys[k], want)
		}
	}
	// Environment makes apic's path absolute, which on Windows adds a drive.
	apic, err := filepath.Abs("/opt/apic/apic")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(keys["PATH"], "/bin-dir"+string(os.PathListSeparator)+filepath.Dir(apic)) {
		t.Errorf("PATH=%q does not start with the binary's directory and apic's", keys["PATH"])
	}
}

// A tool a recording runs is looked for on the recording's PATH.
func TestOnPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "apic"), nil, 0o755); err != nil { //nolint:gosec // a stand-in executable
		t.Fatal(err)
	}
	env := []string{"PATH=" + dir}
	if err := OnPath(env, []string{"apic"}); err != nil {
		t.Errorf("apic is there: %v", err)
	}
	if err := OnPath(env, []string{"apic", "nope"}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("a missing tool: %v", err)
	}
}

// Pick keeps the named items in the order asked for and refuses a name
// that matches nothing.
func TestPick(t *testing.T) {
	items := []string{"01", "02", "08"}
	id := func(s string) string { return s }
	if got, err := Pick(items, id, ""); err != nil || len(got) != 3 {
		t.Errorf("Pick(all) = %v, %v", got, err)
	}
	if got, err := Pick(items, id, "08, 01"); err != nil || strings.Join(got, ",") != "08,01" {
		t.Errorf("Pick(08, 01) = %v, %v", got, err)
	}
	if _, err := Pick(items, id, "03"); err == nil {
		t.Error("Pick(03) found something")
	}
}
