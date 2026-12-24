// Command tapes records the course's VHS tapes the same way every time. It
// builds evic, runs `evic demo` at the address the lessons show, gives
// each tape a scratch directory with the files its lesson's marked blocks
// create and the evic its lesson has in a second terminal
// (scripts/internal/lessons), and runs vhs there with a fixed HOME and
// time zone, so two recordings of a tape differ only in timings and in
// what the demo has published by then. Run it with `task tapes` (vhs,
// ttyd, ffmpeg, curl and jq on PATH, and apic for lesson 7's tape);
// `task tapes:check` validates every tape's syntax with vhs alone, which
// CI does, so a tape that only a person has run cannot quietly break.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hungovercoders/evic/scripts/internal/record"
)

// TapesDir is where the tapes live, relative to the repository root.
const TapesDir = "docs/learn/tapes"

// Tape is one VHS script: its name (01, 05) and its path.
type Tape struct {
	Name string
	Path string
}

// setup is what each tape expects to find beyond a running `evic demo`:
// the state the lesson has built up by the time its terminal parts begin,
// as record.Steps run in its scratch directory. A step that names a
// background block starts the evic the lesson has in a second terminal,
// which runs until the tape ends. A tape not listed needs only the demo.
var setup = map[string][]record.Step{
	// an evic of the reader's own, on 4011
	"02": {{Lesson: "02", Blocks: []int{1}}},
	// the contract, and an evic that checks against it
	"05": {{Lesson: "05", Blocks: []int{2}}, {Lesson: "05", Blocks: []int{3}}},
	// lesson 5's contract, and a mock made from it
	"08": {{Lesson: "05", Blocks: []int{2}}, {Lesson: "08", Blocks: []int{1}}},
	// the feature the tape runs; the lesson runs it as it writes it, the
	// tape shows it first
	"07": {{Lesson: "07", Blocks: []int{4}, Replace: [2]string{"apic test -C shop | tail -3\n", ""}}},
	// lesson 5's contract, the request with a slip in it and the step
	"10": {{Lesson: "05", Blocks: []int{2}}, {Lesson: "10", Blocks: []int{2, 6}}},
}

// needs is what a tape runs besides evic, curl and jq: a missing tool
// would be filmed as "command not found".
var needs = map[string][]string{
	"07": {"apic"},
}

func main() {
	check := flag.Bool("check", false, "validate every tape's syntax with vhs and record nothing")
	prepare := flag.Bool("prepare", false, "set each tape's scratch directory up and keep it, recording nothing")
	only := flag.String("only", "", "comma-separated tape names to record, e.g. 01,05 (default: all)")
	out := flag.String("out", "dist/tapes", "directory to write the GIFs into")
	keep := flag.Bool("keep", false, "keep each tape's scratch directory for inspection")
	flag.Parse()
	tapes, err := Find(".")
	if err == nil {
		tapes, err = record.Pick(tapes, func(t Tape) string { return t.Name }, *only)
	}
	if err != nil {
		fail(err)
	}
	if *check {
		if failed := Validate(tapes, os.Stdout); failed > 0 {
			fail(fmt.Errorf("%d of %d tapes are invalid", failed, len(tapes)))
		}
		return
	}
	if err := recordAll(".", tapes, *out, *keep || *prepare, *prepare); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "tapes:", err)
	os.Exit(1)
}

// Find lists the lesson tapes in order.
func Find(root string) ([]Tape, error) {
	paths, err := filepath.Glob(filepath.Join(root, TapesDir, "*.tape"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var tapes []Tape
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		tapes = append(tapes, Tape{Name: strings.TrimSuffix(filepath.Base(p), ".tape"), Path: abs})
	}
	return tapes, nil
}

// Validate runs `vhs validate` on every tape and returns how many failed,
// reporting each on w.
func Validate(tapes []Tape, w io.Writer) int {
	failed := 0
	for _, t := range tapes {
		cmd := exec.Command("vhs", "validate", t.Path) //nolint:gosec // vhs on the tapes of this repository
		out, err := cmd.CombinedOutput()
		if err != nil {
			failed++
			fmt.Fprintf(w, "✗ %s\n%s\n", t.Path, strings.TrimRight(string(out), "\n"))
			continue
		}
		fmt.Fprintf(w, "✓ %s\n", t.Path)
	}
	return failed
}

func recordAll(root string, tapes []Tape, out string, keep, prepareOnly bool) error {
	// vhs records a shell, so a missing tool would not fail the recording:
	// it would be filmed as "command not found". Check up front for vhs
	// and what it drives, and for curl and jq, which the tapes pipe through.
	for _, tool := range []string{"vhs", "ttyd", "ffmpeg", "curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil && !prepareOnly {
			return fmt.Errorf("%s is not on PATH; recording needs vhs, ttyd and ffmpeg (https://github.com/charmbracelet/vhs#installation), and curl and jq, which the tapes pipe through", tool)
		}
	}
	if err := os.MkdirAll(out, 0o755); err != nil { //nolint:gosec // the GIF directory the caller named
		return err
	}
	bin, err := os.MkdirTemp("", "evic-tapes-bin-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(bin) }()
	evic, err := record.Build(root, bin, "dev")
	if err != nil {
		return err
	}
	for _, t := range tapes {
		if err := recordOne(root, bin, evic, t, out, keep, prepareOnly); err != nil {
			return fmt.Errorf("%s: %w", t.Name, err)
		}
	}
	return nil
}

// recordOne gives the tape a scratch directory with `evic demo` running
// and the state its setup describes, then runs vhs there and moves what
// it wrote into out.
func recordOne(root, bin, evic string, t Tape, out string, keep, prepareOnly bool) error {
	work, err := os.MkdirTemp("", "evic-tapes-"+t.Name+"-*")
	if err != nil {
		return err
	}
	if !keep {
		defer func() { _ = os.RemoveAll(work) }()
	}
	for _, d := range []string{"home", TapesDir} {
		if err := os.MkdirAll(filepath.Join(work, d), 0o755); err != nil { //nolint:gosec // scratch directory
			return err
		}
	}
	env := record.Environment(bin, work)
	if err := record.OnPath(env, needs[t.Name]); err != nil && !prepareOnly {
		return err
	}
	stop, err := prepare(root, evic, work, env, setup[t.Name])
	defer stop()
	if err != nil {
		return err
	}
	if prepareOnly {
		fmt.Printf("%s: prepared in %s\n", t.Name, work)
		return nil
	}
	vhs := exec.Command("vhs", t.Path) //nolint:gosec // vhs on a tape of this repository
	vhs.Dir, vhs.Env, vhs.Stdout, vhs.Stderr = work, env, os.Stdout, os.Stderr
	if err := vhs.Run(); err != nil {
		return fmt.Errorf("vhs: %w", err)
	}
	// A tape's Output is a repository-relative path, written under the
	// scratch directory; the result belongs in out.
	gifs, _ := filepath.Glob(filepath.Join(work, TapesDir, "*.gif"))
	if len(gifs) == 0 {
		return errors.New("vhs wrote no GIF under the scratch directory; does the tape's Output start with " + TapesDir + "/?")
	}
	for _, g := range gifs {
		dst := filepath.Join(out, filepath.Base(g))
		if err := moveFile(g, dst); err != nil {
			return err
		}
		fmt.Printf("%s: wrote %s\n", t.Name, dst)
	}
	if keep {
		fmt.Printf("%s: scratch directory kept at %s\n", t.Name, work)
	}
	return nil
}

// prepare starts evic demo and runs a tape's setup steps in work. What
// it returns stops everything it left running, and is never nil.
func prepare(root, evic, work string, env []string, steps []record.Step) (stop func(), err error) {
	var stops []func()
	stop = func() {
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
	}
	demo, err := record.Demo(evic, work, env)
	if err != nil {
		return stop, err
	}
	stops = append(stops, demo)
	for _, s := range steps {
		running, err := s.Run(root, work, env)
		if err != nil {
			return stop, err
		}
		if running != nil {
			stops = append(stops, running)
		}
	}
	return stop, nil
}

// moveFile renames src to dst, copying when the two are on different
// filesystems (the scratch directory is under the system temp directory,
// the output under the repository), where a rename fails.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	data, err := os.ReadFile(src) //nolint:gosec // the GIF vhs just wrote in the scratch directory
	if err != nil {
		return err
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil { //nolint:gosec // a GIF for the docs, meant to be world-readable
		return err
	}
	return os.Remove(src)
}
