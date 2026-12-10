// Command learncheck runs the commands in the course pages so a lesson
// cannot rot. It builds evic, starts `evic demo` in a scratch directory,
// then takes every fenced block in the site's learn/*.md that follows a
// marker comment and runs it there with `sh -e`, in page order.
//
// `<!-- learn -->` marks a block to run. `<!-- learn:background <url> -->`
// marks one the reader runs in a second terminal, an `evic serve` say:
// it is started, waited for until the URL answers 200, and stopped when
// its page ends. Blocks that need a broker, an editor or a terminal UI
// are not marked, and nor is the one that tells the reader to start `evic
// demo`, which is running already.
//
// Run it with `task learn:check`; CI runs it on every change. The lesson
// on apic needs `apic` on PATH, or APIC set to its path.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Learn holds the course, relative to the repository root. Addr is
// where the lessons say `evic demo` listens.
const (
	Learn = "website/src/content/docs/learn"
	Addr  = "127.0.0.1:4010"
)

// Block is one fenced block of a page that the harness runs.
type Block struct {
	File string
	Line int    // of the opening fence
	Code string // what is between the fences
	// Wait is set on a background block: the URL that answers 200 once
	// what the block started is ready.
	Wait string
}

// verbose prints each block's output as well as its verdict.
var verbose bool

func main() {
	dir := flag.String("docs", Learn, "directory holding the pages")
	keep := flag.Bool("keep", false, "keep the scratch directory for inspection")
	flag.BoolVar(&verbose, "v", false, "print what each block printed, to compare with the page")
	flag.Parse()
	if err := run(*dir, *keep); err != nil {
		fmt.Fprintln(os.Stderr, "learncheck:", err)
		os.Exit(1)
	}
}

// Extract finds the marked blocks of a page.
func Extract(file, text string) []Block {
	var blocks []Block
	var pending *Block
	var code []string
	inside := false
	for n, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case inside && strings.HasPrefix(trimmed, "```"):
			pending.Code = strings.Join(code, "\n") + "\n"
			blocks, pending, code, inside = append(blocks, *pending), nil, nil, false
		case inside:
			code = append(code, line)
		case pending != nil && strings.HasPrefix(trimmed, "```"):
			pending.Line, inside = n+1, true
		case trimmed == "<!-- learn -->":
			pending = &Block{File: file}
		case strings.HasPrefix(trimmed, "<!-- learn:background ") && strings.HasSuffix(trimmed, " -->"):
			url := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "<!-- learn:background "), " -->"))
			pending = &Block{File: file, Wait: url}
		case trimmed != "":
			pending = nil // a marker speaks for the block straight after it
		}
	}
	return blocks
}

func pagesOf(dir string) ([]Block, int, error) {
	pages, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return nil, 0, err
	}
	sort.Strings(pages)
	var blocks []Block
	for _, p := range pages {
		data, err := os.ReadFile(p) //nolint:gosec // the course pages, by glob
		if err != nil {
			return nil, 0, err
		}
		blocks = append(blocks, Extract(p, string(data))...)
	}
	if len(blocks) == 0 {
		return nil, 0, fmt.Errorf("no runnable blocks under %s (mark one with <!-- learn -->)", dir)
	}
	return blocks, len(pages), nil
}

// build puts evic, and apic when APIC names it, in a bin directory of
// the scratch one, and returns the PATH that finds them first.
func build(work string) (string, error) {
	bin := filepath.Join(work, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil { //nolint:gosec // scratch directory
		return "", err
	}
	evic := filepath.Join(bin, "evic")
	if runtime.GOOS == "windows" {
		evic += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", evic, "./cmd/evic") //nolint:gosec // the output path is the scratch directory this process just made
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("building evic: %w", err)
	}
	path := bin + string(os.PathListSeparator) + os.Getenv("PATH")
	if apic := os.Getenv("APIC"); apic != "" {
		abs, err := filepath.Abs(apic)
		if err != nil {
			return "", err
		}
		path = bin + string(os.PathListSeparator) + filepath.Dir(abs) + string(os.PathListSeparator) + os.Getenv("PATH")
	}
	return path, nil
}

func run(dir string, keep bool) error {
	blocks, pages, err := pagesOf(dir)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "learncheck-*")
	if err != nil {
		return err
	}
	if !keep {
		defer func() { _ = os.RemoveAll(work) }()
	}
	path, err := build(work)
	if err != nil {
		return err
	}
	// Local requests must not go through a proxy the environment names.
	env := append(os.Environ(), "PATH="+path, "NO_COLOR=1", "NO_PROXY=127.0.0.1,localhost", "no_proxy=127.0.0.1,localhost")

	// The lessons say `evic demo` listens on 4010, so it must here. The
	// made-up service is hurried along: the events are the same ones.
	if ln, err := net.Listen("tcp", Addr); err != nil {
		return fmt.Errorf("%s is in use: stop what listens there (an evic demo?) and run again", Addr)
	} else {
		_ = ln.Close()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	evic := filepath.Join(work, "bin", "evic")
	if runtime.GOOS == "windows" {
		evic += ".exe"
	}
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the binary this script has just built
	demo := exec.CommandContext(ctx, evic, "demo", "--addr", Addr, "--every", "250ms") //nolint:gosec // the binary built a moment ago, in the scratch directory
	demo.Dir, demo.Env = work, env
	if err := demo.Start(); err != nil {
		return fmt.Errorf("starting evic demo: %w", err)
	}
	// One round of the demo's story is six events: wait for two rounds,
	// so every event a lesson asks about has been heard.
	if err := waitFor("http://"+Addr+"/v1/events?where=id:demo-12", `"count":1`, 20*time.Second); err != nil {
		return fmt.Errorf("evic demo: %w", err)
	}
	fmt.Printf("learncheck: evic demo on %s, %d blocks from %d pages\n", Addr, len(blocks), pages)

	failed := runBlocks(ctx, blocks, work, env)
	if keep {
		fmt.Println("learncheck: scratch directory kept at", work)
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d blocks failed", failed, len(blocks))
	}
	return nil
}

// runBlocks runs each block in order and reports how many failed. What
// a page started in the background is stopped when the page ends.
func runBlocks(ctx context.Context, blocks []Block, work string, env []string) int {
	failed := 0
	var background []*exec.Cmd
	stop := func() {
		for _, cmd := range background {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		background = nil
	}
	defer stop()
	for i, b := range blocks {
		if i > 0 && blocks[i-1].File != b.File {
			stop()
		}
		where := fmt.Sprintf("%s:%d", b.File, b.Line)
		if b.Wait != "" {
			// exec, so that stopping the shell stops what it started.
			cmd := exec.CommandContext(ctx, "sh", "-e", "-c", "exec "+strings.TrimSpace(b.Code)) //nolint:gosec // running the course's own commands is the job
			cmd.Dir, cmd.Env = work, env
			err := cmd.Start()
			if err == nil {
				background = append(background, cmd)
				err = waitFor(b.Wait, "", 15*time.Second)
			}
			if err != nil {
				failed++
				fmt.Printf("✗ %s (background)\n    %v\n", where, err)
				continue
			}
			fmt.Printf("✓ %s (background)\n", where)
			continue
		}
		cmd := exec.CommandContext(ctx, "sh", "-e") //nolint:gosec // running the course's own commands is the job
		cmd.Dir, cmd.Env = work, env
		cmd.Stdin = strings.NewReader(b.Code)
		out, err := cmd.CombinedOutput()
		if err != nil {
			failed++
			fmt.Printf("✗ %s\n%s\n", where, indent(strings.TrimRight(string(out), "\n")))
			continue
		}
		fmt.Printf("✓ %s\n", where)
		if verbose && len(out) > 0 {
			fmt.Println(indent(strings.TrimRight(string(out), "\n")))
		}
	}
	return failed
}

// waitFor polls url until it answers 200 with a body holding want, or
// the deadline passes.
func waitFor(url, want string, timeout time.Duration) error {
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

func indent(s string) string {
	var b strings.Builder
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		b.WriteString("    " + sc.Text() + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
