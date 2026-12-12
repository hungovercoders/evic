// Package record is what the course's recorders share. scripts/tapes and
// scripts/episodes both run `evic demo` at the address the lessons show,
// run a lesson's own commands as setup in a scratch directory, and hand
// vhs an environment with nothing of the recording machine's in the
// picture; one copy of each keeps the two recordings alike.
package record

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hungovercoders/evic/scripts/internal/lessons"
)

// Addr is where the lessons say `evic demo` listens; a recording's
// picture carries it, so it is not negotiable.
const Addr = "127.0.0.1:4010"

// Step is one piece of a recording's setup: a shell snippet, or marked
// blocks of a lesson page (1-based, in page order), optionally with a
// text substitution applied to them first. A snippet with Wait, or a
// block the page marks as background, is started and left running until
// the recording ends: an `evic serve` the lesson has in a second terminal.
type Step struct {
	Sh      string
	Wait    string // with Sh: the URL that answers 200 once the snippet is ready
	Lesson  string // the page's number prefix, "05"
	Blocks  []int
	Replace [2]string
}

// Code is the shell the step runs and, for one left running, the URL to
// wait for: its snippet, or the lesson blocks it names (from blocks, the
// lesson's marked blocks in page order), with the substitution applied. A
// substitution that matches none of the blocks is an error, since the
// step would silently run the unchanged lesson commands, and so is a
// background block that is not a step of its own.
func (s Step) Code(blocks []lessons.Block) (code, wait string, err error) {
	if s.Sh != "" {
		return s.Sh + "\n", s.Wait, nil
	}
	var b strings.Builder
	for _, n := range s.Blocks {
		if n < 1 || n > len(blocks) {
			return "", "", fmt.Errorf("lesson %s has %d marked blocks, no block %d", s.Lesson, len(blocks), n)
		}
		if w := blocks[n-1].Wait; w != "" {
			if len(s.Blocks) > 1 {
				return "", "", fmt.Errorf("block %d of lesson %s runs in the background: give it a setup step of its own", n, s.Lesson)
			}
			wait = w
		}
		b.WriteString(blocks[n-1].Code)
	}
	code = b.String()
	if s.Replace[0] != "" {
		if !strings.Contains(code, s.Replace[0]) {
			return "", "", fmt.Errorf("nothing to replace: %q is not in blocks %v of lesson %s", s.Replace[0], s.Blocks, s.Lesson)
		}
		code = strings.ReplaceAll(code, s.Replace[0], s.Replace[1])
	}
	return code, wait, nil
}

// Run reads the step's lesson, if it names one, and runs its code in
// work. For a step left running, stop ends it; otherwise stop is nil.
func (s Step) Run(root, work string, env []string) (stop func(), err error) {
	var blocks []lessons.Block
	if s.Sh == "" {
		if blocks, err = lessons.Blocks(root, s.Lesson); err != nil {
			return nil, err
		}
	}
	code, wait, err := s.Code(blocks)
	if err != nil {
		return nil, err
	}
	if wait != "" {
		return Background(work, env, code, wait)
	}
	return nil, Shell(work, env, code)
}

// Shell runs code with sh -e in work, as learncheck runs the lessons'
// blocks, with colour off since nothing is recording.
func Shell(work string, env []string, code string) error {
	cmd := exec.Command("sh", "-e") //nolint:gosec // the course's own commands, as learncheck runs them
	cmd.Dir, cmd.Env, cmd.Stdin = work, append(env, "NO_COLOR=1"), strings.NewReader(code)
	if o, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("setup failed: %w\n%s", err, o)
	}
	return nil
}

// Background starts code in work and returns once wait answers 200. It
// is exec'd, so that stopping the shell stops what it started.
func Background(work string, env []string, code, wait string) (stop func(), err error) {
	cmd := exec.Command("sh", "-e", "-c", "exec "+strings.TrimSpace(code)) //nolint:gosec // the course's own commands, as learncheck runs them
	cmd.Dir, cmd.Env = work, append(env, "NO_COLOR=1")
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("setup failed: %w", err)
	}
	stop = func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	if err := WaitFor(wait, "", 15*time.Second); err != nil {
		stop()
		return nil, fmt.Errorf("setup failed: %s: %w", strings.TrimSpace(code), err)
	}
	return stop, nil
}

// Environment is what a recording's setup and vhs run under: the fresh
// evic in bin first on PATH, then the apic that APIC names (the lesson on
// apic runs it), a HOME of its own under work, UTC and a UTF-8 locale,
// and nothing of the recording machine's that would show in the picture
// or change it: no NO_COLOR, no proxy to send a loopback request through
// and no EVIC_ variable, since an exported EVIC_URL would point `evic
// mcp` and `evic init` somewhere else in every shot.
func Environment(bin, work string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch upper := strings.ToUpper(k); {
		case upper == "PATH", upper == "HOME", upper == "TZ", upper == "LANG", upper == "LC_ALL", upper == "NO_COLOR",
			upper == "HTTP_PROXY", upper == "HTTPS_PROXY", upper == "ALL_PROXY", upper == "NO_PROXY",
			strings.HasPrefix(upper, "EVIC_"):
			continue
		}
		env = append(env, kv)
	}
	path := bin
	if apic := os.Getenv("APIC"); apic != "" {
		if abs, err := filepath.Abs(apic); err == nil {
			path += string(os.PathListSeparator) + filepath.Dir(abs)
		}
	}
	return append(env,
		"PATH="+path+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+filepath.Join(work, "home"),
		"TZ=UTC",
		"LANG=C.UTF-8",
	)
}

// Build compiles evic into bin, stamped with version, and returns its path.
func Build(root, bin, version string) (string, error) {
	evic := filepath.Join(bin, "evic")
	if runtime.GOOS == "windows" {
		evic += ".exe"
	}
	ldflags := "-s -w -X github.com/hungovercoders/evic/internal/cli.Version=" + version
	build := exec.Command("go", "build", "-ldflags", ldflags, "-o", evic, "./cmd/evic") //nolint:gosec // the output path is the scratch directory the caller just made
	build.Dir, build.Stderr = root, os.Stderr
	if err := build.Run(); err != nil {
		return "", fmt.Errorf("building evic: %w", err)
	}
	return evic, nil
}

// Demo starts `evic demo` on Addr, as every lesson asks its reader to,
// and returns once it has published one round of its story (six events),
// so every event a lesson asks about has been heard. It waits a few
// seconds for the port when a recording's own `evic demo` is still
// letting go of it.
func Demo(evic, work string, env []string) (stop func(), err error) {
	for deadline := time.Now().Add(5 * time.Second); ; {
		ln, err := net.Listen("tcp", Addr)
		if err == nil {
			_ = ln.Close()
			break
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the lessons show %s, which is in use (an evic demo?): %w", Addr, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the binary this script has just built
	cmd := exec.Command(evic, "demo", "--addr", Addr) //nolint:gosec // the binary built a moment ago, in a scratch directory
	cmd.Dir, cmd.Env = work, env
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting evic demo: %w", err)
	}
	stop = func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	if err := WaitFor("http://"+Addr+"/v1/events?where=id:demo-6", `"count":1`, 30*time.Second); err != nil {
		stop()
		return nil, fmt.Errorf("evic demo: %w", err)
	}
	return stop, nil
}

// OnPath reports the first of names that is not on the PATH of env: a
// tool a recording runs would otherwise be filmed as "command not found".
func OnPath(env, names []string) error {
	path := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	for _, name := range names {
		found := false
		for _, dir := range filepath.SplitList(path) {
			if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s is not on PATH, and the recording runs it; for apic, set APIC to its path", name)
		}
	}
	return nil
}

// WaitFor polls url until it answers 200 with a body holding want, or
// the timeout passes. It never goes through a proxy: the address is a
// loopback one.
func WaitFor(url, want string, timeout time.Duration) error {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		res, err := client.Get(url) //nolint:gosec,noctx // a loopback URL the course names
		if err == nil {
			body := make([]byte, 4096)
			n, _ := res.Body.Read(body)
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && strings.Contains(string(body[:n]), want) {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New(url + " did not answer in time")
}

// Pick keeps the items named in only, comma-separated, in the order
// given; an empty only keeps them all, and a name that matches nothing is
// an error, since a typo would otherwise record nothing and say so late.
func Pick[T any](items []T, name func(T) string, only string) ([]T, error) {
	if only == "" {
		return items, nil
	}
	var picked []T
	for _, n := range strings.Split(only, ",") {
		n = strings.TrimSpace(n)
		found := false
		for _, it := range items {
			if name(it) == n {
				picked = append(picked, it)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("no %q among %s", n, names(items, name))
		}
	}
	return picked, nil
}

func names[T any](items []T, name func(T) string) string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = name(it)
	}
	return strings.Join(out, ", ")
}
