// Command agenteval runs the skills' evals (skills/<skill>/evals/evals.json,
// one file per skill of the pack) through the Claude Code CLI, each in a
// fresh project beside a running `evic demo`, once with the skill
// installed and once without, and scores what the agent did rather than
// only what it answered: whether the task's outcome holds in the files or
// in what evic says, which files it changed, how many times it ran evic
// or asked its API, and how many of those evic refused. Token counts hide
// those, and they are what a briefing is for.
//
// It needs `claude` on PATH with credentials (ANTHROPIC_API_KEY, or a
// signed-in CLI) and makes real model calls, so it is `task agent:eval`
// and a monthly workflow with a manual trigger, not part of `task check`.
// Each project is a temporary directory outside the repository, so the
// agent sees no AGENTS.md, CLAUDE.md or skills/ of evic's own and the
// baseline is a true one. For the evic skill the baseline has no skill at
// all; for event-design it has the evic skill, so the lift measured is
// the knowledge skill's own rather than knowing how to run evic. The
// transcript, the score and the verify output are copied to
// bin/agent-eval/<eval>-<variant>-<run>/ and the scores to
// bin/agent-eval/results.json. The exit status is 1 when a with-skill run
// fails its checks.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hungovercoders/evic/skills"
)

// Eval is one task from an evals.json. Skill is the file's skill_name,
// set by loadEvals: the skill the "with" variant installs. Files are
// written into the project before the agent starts, by slash path, and
// Setup is a shell command run there after them (evic on PATH, EVIC_URL
// set), for what a file cannot hold, such as `evic init --apic`.
type Eval struct {
	ID             int               `json:"id"`
	Skill          string            `json:"-"`
	Name           string            `json:"name"`
	Prompt         string            `json:"prompt"`
	ExpectedOutput string            `json:"expected_output"`
	Files          map[string]string `json:"files"`
	Setup          string            `json:"setup"`
	Checks         Checks            `json:"checks"`
}

// Checks is what makes an eval pass or fail without a judge: a command
// run in the project after the agent (with sh, evic on PATH, EVIC_URL
// set to the demo, and curl and jq available), which must exit 0 and
// whose output must contain each string, and the project files the
// agent may change: a path, or a directory written with a trailing slash
// for anything under it.
type Checks struct {
	Verify         string   `json:"verify"`
	VerifyContains []string `json:"verify_contains"`
	FilesMayChange []string `json:"files_may_change"`
}

// Score is what one run came to.
type Score struct {
	Eval         int      `json:"eval"`
	Skill        string   `json:"skill"`
	Name         string   `json:"name"`
	Variant      string   `json:"variant"` // "with" or "without" the skill
	Run          int      `json:"run"`
	Passed       bool     `json:"passed"`
	Reasons      []string `json:"reasons,omitempty"`
	EvicCalls    int      `json:"evic_calls"`
	Refusals     int      `json:"refusals"`
	ToolCalls    int      `json:"tool_calls"`
	Turns        int      `json:"turns"`
	FilesChanged []string `json:"files_changed"`
	CostUSD      float64  `json:"cost_usd"`
	DurationS    float64  `json:"duration_s"`
	Answer       string   `json:"answer"`
	Error        string   `json:"error,omitempty"`
}

func main() {
	evalsPath := flag.String("evals", DefaultEvals(), "the evals files to run, comma-separated, each under skills/<skill>/evals")
	out := flag.String("out", filepath.Join("bin", "agent-eval"), "where transcripts and scores go")
	runs := flag.Int("runs", 1, "runs per eval and variant")
	model := flag.String("model", "", "model for the agent (the CLI's default when empty)")
	claude := flag.String("claude", "claude", "the Claude Code CLI")
	timeout := flag.Duration("timeout", 15*time.Minute, "limit per run")
	maxTurns := flag.Int("max-turns", 60, "turns the agent may take")
	baseline := flag.Bool("baseline", true, "also run each eval without the skill")
	only := flag.Int("only", 0, "run one eval by id")
	flag.Parse()
	if err := run(strings.Split(*evalsPath, ","), *out, *runs, *model, *claude, *timeout, *maxTurns, *baseline, *only); err != nil {
		fmt.Fprintln(os.Stderr, "agenteval:", err)
		os.Exit(1)
	}
}

func run(evalsPaths []string, out string, runs int, model, claude string, timeout time.Duration, maxTurns int, baseline bool, only int) error {
	evals, err := loadAll(evalsPaths)
	if err != nil {
		return err
	}
	if evals, err = chosen(evals, only); err != nil {
		return fmt.Errorf("%w in %s", err, strings.Join(evalsPaths, ", "))
	}
	if err := os.MkdirAll(out, 0o750); err != nil {
		return err
	}
	evic, err := build(out)
	if err != nil {
		return err
	}
	variants := []string{"with"}
	if baseline {
		variants = append(variants, "without")
	}
	var scores []Score
	for _, e := range evals {
		for _, variant := range variants {
			for i := 1; i <= runs; i++ {
				fmt.Fprintf(os.Stderr, "eval %d %s, %s the %s skill, run %d\n", e.ID, e.Name, variant, e.Skill, i)
				s := runOne(e, variant, i, out, evic, model, claude, timeout, maxTurns)
				scores = append(scores, s)
				fmt.Fprintln(os.Stderr, "  "+line(s))
			}
		}
	}
	data, err := json.MarshalIndent(scores, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "results.json"), data, 0o600); err != nil {
		return err
	}
	fmt.Print(Table(scores))
	if failed := Regressions(scores); len(failed) > 0 {
		return fmt.Errorf("%d with-skill run(s) failed: %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// chosen is the evals to run: all of them, or the one whose id is only.
func chosen(evals []Eval, only int) ([]Eval, error) {
	if only == 0 {
		return evals, nil
	}
	for _, e := range evals {
		if e.ID == only {
			return []Eval{e}, nil
		}
	}
	return nil, fmt.Errorf("-only %d: no such eval", only)
}

// loadAll reads every evals file. -only and the result directories name
// an eval by id, so the ids are unique across the files.
func loadAll(paths []string) ([]Eval, error) {
	var evals []Eval
	seen := map[int]string{}
	for _, path := range paths {
		loaded, err := loadEvals(path)
		if err != nil {
			return nil, err
		}
		for _, e := range loaded {
			if other, dup := seen[e.ID]; dup {
				return nil, fmt.Errorf("eval %d is in both %s and %s", e.ID, other, path)
			}
			seen[e.ID] = path
		}
		evals = append(evals, loaded...)
	}
	return evals, nil
}

// DefaultEvals is every skill's evals file under the working directory,
// comma-separated, as -evals takes them: skills/<skill>/evals/evals.json
// for each directory under skills/ that has one. Empty away from the
// repository root, which run reports rather than opening "".
func DefaultEvals() string {
	matches, _ := filepath.Glob(filepath.Join("skills", "*", "evals", "evals.json"))
	sort.Strings(matches)
	return strings.Join(matches, ",")
}

// loadEvals reads one evals file. Its skill_name is the skill the "with"
// variant installs, so it must be one the binary carries.
func loadEvals(path string) ([]Eval, error) {
	if path == "" {
		return nil, errors.New("no skills/*/evals/evals.json under the working directory; run from the repository root or pass -evals")
	}
	data, err := os.ReadFile(path) //nolint:gosec // the evals file named on the command line
	if err != nil {
		return nil, err
	}
	var file struct {
		Skill string `json:"skill_name"`
		Evals []Eval `json:"evals"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if !skills.Has(file.Skill) {
		return nil, fmt.Errorf("%s: skill_name %q is not a skill the binary carries (%s)", path, file.Skill, strings.Join(skills.Names(), ", "))
	}
	if len(file.Evals) == 0 {
		return nil, fmt.Errorf("%s holds no evals", path)
	}
	for i := range file.Evals {
		file.Evals[i].Skill = file.Skill
	}
	return file.Evals, nil
}

// installed says which skills `evic skill install` puts in the project
// for a variant: the evic skill and the eval's own for "with"; for
// "without", nothing when the eval is the evic skill's own, else the
// evic skill, so the baseline knows how to run evic and the difference
// is the knowledge.
func installed(e Eval, variant string) []string {
	switch {
	case variant == "with" && e.Skill == skills.Name:
		return []string{skills.Name}
	case variant == "with":
		return []string{skills.Name, e.Skill}
	case e.Skill == skills.Name:
		return nil
	}
	return []string{skills.Name}
}

// build compiles evic into out, so the agent runs the tree under test.
func build(out string) (string, error) {
	bin, err := filepath.Abs(filepath.Join(out, "evic"))
	if err != nil {
		return "", err
	}
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/evic") //nolint:gosec // the output path this program chose, under -out
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("building evic: %w", err)
	}
	return bin, nil
}

// prepare makes the project the agent works in: the eval's files, its
// setup command, and the skills the variant calls for.
func prepare(e Eval, variant, project, evic string, env []string) error {
	for rel, content := range e.Files {
		path := filepath.Join(project, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			return err
		}
	}
	if e.Setup != "" {
		setup := exec.Command("sh", "-c", e.Setup) //nolint:gosec // the eval's own setup command, from the repository's evals file; nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
		setup.Dir, setup.Env = project, env
		if outb, err := setup.CombinedOutput(); err != nil {
			return fmt.Errorf("setup: %w: %s", err, outb)
		}
	}
	for _, name := range installed(e, variant) {
		if outb, err := exec.Command(evic, "skill", "install", name, "-C", project).CombinedOutput(); err != nil { //nolint:gosec // the binary this program just built; nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
			return fmt.Errorf("installing the %s skill: %w: %s", name, err, outb)
		}
	}
	return nil
}

// runOne starts evic demo, makes a fresh project beside it (prepare),
// lets the agent at it, then scores the transcript and the project.
func runOne(e Eval, variant string, n int, out, evic, model, claude string, timeout time.Duration, maxTurns int) Score {
	s := Score{Eval: e.ID, Skill: e.Skill, Name: e.Name, Variant: variant, Run: n}
	keep, err := filepath.Abs(filepath.Join(out, fmt.Sprintf("%d-%s-%d", e.ID, variant, n)))
	if err == nil {
		err = os.RemoveAll(keep)
	}
	if err == nil {
		err = os.MkdirAll(keep, 0o750)
	}
	if err != nil {
		s.Error = err.Error()
		return s
	}
	// The agent works outside the repository: Claude Code reads the
	// AGENTS.md and CLAUDE.md above its working directory, and the
	// baseline must not find evic's own, nor skills/evic to read.
	dir, err := os.MkdirTemp("", "evic-agent-eval-")
	if err != nil {
		s.Error = err.Error()
		return s
	}
	defer func() {
		for _, name := range []string{"transcript.jsonl", "claude.err", "demo.log", "verify.out"} {
			if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil { //nolint:gosec // a file this program wrote in its own temporary directory
				_ = os.WriteFile(filepath.Join(keep, name), data, 0o600) //nolint:gosec // the keep directory the caller named
			}
		}
		_ = os.RemoveAll(dir)
	}()
	project := filepath.Join(dir, "project")
	if err := os.MkdirAll(project, 0o750); err != nil {
		s.Error = err.Error()
		return s
	}
	url, stop, err := startDemo(evic, dir)
	if err != nil {
		s.Error = err.Error()
		return s
	}
	defer stop()
	env := append(os.Environ(), "PATH="+filepath.Dir(evic)+string(os.PathListSeparator)+os.Getenv("PATH"), "EVIC_URL="+url)
	if err := prepare(e, variant, project, evic, env); err != nil {
		s.Error = err.Error()
		return s
	}
	before, err := snapshot(project)
	if err != nil {
		s.Error = err.Error()
		return s
	}

	prompt := strings.NewReplacer("<dir>", project, "<url>", url).Replace(e.Prompt)
	started := time.Now()
	t, err := runAgent(claude, model, prompt, project, dir, env, timeout, maxTurns)
	if err != nil {
		s.Error = err.Error()
	}
	after, err := snapshot(project)
	if err != nil {
		s.Error = err.Error()
		return s
	}
	verified, verifyErr := verify(e, project, dir, env)
	Grade(&s, t, Changed(before, after), verified, verifyErr, e.Checks)
	if s.DurationS == 0 {
		// The transcript's own duration when the run finished; the wall
		// clock when it did not get that far.
		s.DurationS = time.Since(started).Seconds()
	}
	if data, err := json.MarshalIndent(s, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(keep, "score.json"), data, 0o600)
	}
	return s
}

// startDemo runs evic demo on a free port, logging to dir, and returns
// its address once it answers and what stops it.
func startDemo(evic, dir string) (string, func(), error) {
	url := fmt.Sprintf("http://127.0.0.1:%d", freePort())
	demoLog, err := os.Create(filepath.Join(dir, "demo.log")) //nolint:gosec // a log in the run directory this program made
	if err != nil {
		return "", nil, err
	}
	demo := exec.Command(evic, "demo", "--addr", strings.TrimPrefix(url, "http://"), "--every", "300ms") //nolint:gosec // the binary this program just built; nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	demo.Stdout, demo.Stderr = demoLog, demoLog
	if err := demo.Start(); err != nil {
		_ = demoLog.Close()
		return "", nil, fmt.Errorf("starting evic demo: %w", err)
	}
	stop := func() {
		_ = demo.Process.Signal(os.Interrupt)
		_ = demo.Wait()
		_ = demoLog.Close()
	}
	if err := waitFor(url+"/v1/health", 20*time.Second); err != nil {
		stop()
		return "", nil, err
	}
	return url, stop, nil
}

// runAgent gives the prompt to the Claude Code CLI in the project and
// returns what its transcript, kept in dir, holds. The transcript is
// read whether or not the CLI finished, so a run that timed out is still
// scored on what it did.
func runAgent(claude, model, prompt, project, dir string, env []string, timeout time.Duration, maxTurns int) (Transcript, error) {
	args := []string{"-p", prompt, "--output-format", "stream-json", "--verbose", "--max-turns", strconv.Itoa(maxTurns), "--allowedTools", "Bash,Read,Edit,Write,Glob,Grep"}
	if model != "" {
		args = append(args, "--model", model)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	agent := exec.CommandContext(ctx, claude, args...) //nolint:gosec // the CLI named on the command line, with the eval's prompt; nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	agent.Dir, agent.Env = project, env
	path := filepath.Join(dir, "transcript.jsonl")
	transcript, err := os.Create(path) //nolint:gosec // the transcript in the run directory this program made
	if err != nil {
		return Transcript{}, err
	}
	var stderr bytes.Buffer
	agent.Stdout, agent.Stderr = transcript, &stderr
	runErr := agent.Run()
	_ = transcript.Close()
	_ = os.WriteFile(filepath.Join(dir, "claude.err"), stderr.Bytes(), 0o600)
	if runErr != nil {
		runErr = fmt.Errorf("claude: %w", runErr)
		if ctx.Err() != nil {
			runErr = fmt.Errorf("claude: timed out after %s", timeout)
		}
	}
	f, err := os.Open(path) //nolint:gosec // the transcript this program just wrote
	if err != nil {
		return Transcript{}, err
	}
	defer func() { _ = f.Close() }()
	return Parse(f), runErr
}

// verify runs the eval's verify command in the project and keeps what
// it printed beside the transcript.
func verify(e Eval, project, dir string, env []string) (string, error) {
	if e.Checks.Verify == "" {
		return "", nil
	}
	v := exec.Command("sh", "-c", e.Checks.Verify) //nolint:gosec // the eval's own verify command, from the repository's evals file; nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	v.Dir, v.Env = project, env
	outb, err := v.CombinedOutput()
	_ = os.WriteFile(filepath.Join(dir, "verify.out"), outb, 0o600)
	return string(outb), err
}

// Call is one tool call the agent made.
type Call struct {
	Name  string
	Input string // the input as compact JSON
}

// Transcript is what the stream-json output of `claude -p` holds that
// the scoring reads.
type Transcript struct {
	Calls      []Call
	Results    []string // tool results, as text
	Turns      int
	CostUSD    float64
	DurationMS int64
	Answer     string
	IsError    bool
}

// Parse reads a stream-json transcript: one JSON event per line, of
// which the assistant's tool calls, the tool results handed back and
// the final result event are kept.
func Parse(r io.Reader) Transcript {
	var t Transcript
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Content []json.RawMessage `json:"content"`
			} `json:"message"`
			Result     string  `json:"result"`
			IsError    bool    `json:"is_error"`
			NumTurns   int     `json:"num_turns"`
			CostUSD    float64 `json:"total_cost_usd"`
			DurationMS int64   `json:"duration_ms"`
			Subtype    string  `json:"subtype"`
		}
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "assistant", "user":
			for _, raw := range ev.Message.Content {
				var block struct {
					Type    string          `json:"type"`
					Name    string          `json:"name"`
					Input   json.RawMessage `json:"input"`
					Content json.RawMessage `json:"content"`
				}
				if json.Unmarshal(raw, &block) != nil {
					continue
				}
				switch block.Type {
				case "tool_use":
					var compact bytes.Buffer
					_ = json.Compact(&compact, block.Input)
					t.Calls = append(t.Calls, Call{Name: block.Name, Input: compact.String()})
				case "tool_result":
					t.Results = append(t.Results, resultText(block.Content))
				}
			}
		case "result":
			t.Turns, t.CostUSD, t.DurationMS, t.Answer, t.IsError = ev.NumTurns, ev.CostUSD, ev.DurationMS, ev.Result, ev.IsError
		}
	}
	return t
}

// resultText flattens a tool result's content, a string or a list of
// text blocks, to text.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var b strings.Builder
		for _, bl := range blocks {
			b.WriteString(bl.Text)
			b.WriteString("\n")
		}
		return b.String()
	}
	return string(raw)
}

// refusalSigns are what evic answers to a question, a flag or a command
// it does not take; each one is a guess the agent had to make.
var refusalSigns = []string{`"code":"bad-`, `"code": "bad-`, "unknown flag", "unknown command", "unknown shorthand flag"}

// Grade fills a score from the transcript, the files the agent changed
// and the verify command's output and exit status.
func Grade(s *Score, t Transcript, changed []string, verified string, verifyErr error, checks Checks) {
	s.ToolCalls = len(t.Calls)
	s.Turns, s.CostUSD, s.Answer = t.Turns, t.CostUSD, t.Answer
	if t.DurationMS > 0 {
		s.DurationS = float64(t.DurationMS) / 1000
	}
	s.EvicCalls, s.Refusals = count(t)
	s.FilesChanged = changed
	s.Passed = true
	if t.IsError || (t.Answer == "" && len(t.Calls) == 0) {
		s.Passed = false
		s.Reasons = append(s.Reasons, "the agent did not finish")
	}
	if verifyErr != nil {
		s.Passed = false
		s.Reasons = append(s.Reasons, "verify failed: "+verifyErr.Error())
	}
	for _, want := range checks.VerifyContains {
		if !strings.Contains(verified, want) {
			s.Passed = false
			s.Reasons = append(s.Reasons, fmt.Sprintf("verify output lacks %q", want))
		}
	}
	allowed := map[string]bool{}
	for _, f := range checks.FilesMayChange {
		allowed[filepath.ToSlash(f)] = true
	}
	for _, f := range changed {
		if !allowed[f] && !under(f, checks.FilesMayChange) {
			s.Passed = false
			s.Reasons = append(s.Reasons, "changed "+f)
		}
	}
}

// count says how many times the agent ran evic or asked its API, and
// how many tool results carry a refusal.
func count(t Transcript) (calls, refusals int) {
	for _, c := range t.Calls {
		if c.Name == "Bash" {
			calls += strings.Count(c.Input, "evic ") + strings.Count(c.Input, "/v1/")
		}
	}
	for _, r := range t.Results {
		for _, sign := range refusalSigns {
			if strings.Contains(r, sign) {
				refusals++
				break
			}
		}
	}
	return calls, refusals
}

// under reports whether file is inside one of the directories among
// may, which are the entries that end in a slash: an eval whose answer
// is a file the agent names says which directory it may fill.
func under(file string, may []string) bool {
	for _, m := range may {
		if strings.HasSuffix(m, "/") && strings.HasPrefix(file, filepath.ToSlash(m)) {
			return true
		}
	}
	return false
}

// ignoredDirs are the directories a snapshot leaves out: the skills the
// variant installs.
var ignoredDirs = map[string]bool{".claude": true, ".agents": true}

// snapshot hashes every file under dir, by slash path.
func snapshot(dir string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if ignoredDirs[d.Name()] && path != dir {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path) //nolint:gosec // a file of the scratch project this program wrote
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		rel, _ := filepath.Rel(dir, path)
		out[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	return out, err
}

// Changed lists the files added, removed or rewritten between two
// snapshots.
func Changed(before, after map[string]string) []string {
	var out []string
	for f, sum := range after {
		if before[f] != sum {
			out = append(out, f)
		}
	}
	for f := range before {
		if _, ok := after[f]; !ok {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// Regressions names the with-skill runs that failed: the skill exists
// to prevent exactly those.
func Regressions(scores []Score) []string {
	var out []string
	for _, s := range scores {
		if s.Variant == "with" && (!s.Passed || s.Error != "") {
			out = append(out, fmt.Sprintf("eval %d run %d", s.Eval, s.Run))
		}
	}
	return out
}

func line(s Score) string {
	state := "pass"
	if !s.Passed {
		state = "FAIL"
	}
	if s.Error != "" {
		state = "ERROR " + s.Error
	}
	return fmt.Sprintf("%s · %d evic calls · %d refusals · %d tool calls · %d turns · $%.2f · %.0fs", state, s.EvicCalls, s.Refusals, s.ToolCalls, s.Turns, s.CostUSD, s.DurationS)
}

// Table renders the scores as Markdown, for the job summary and the eye.
func Table(scores []Score) string {
	var b strings.Builder
	b.WriteString("| eval | skill | run | result | evic calls | refusals | tool calls | turns | files changed | cost | time |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, s := range scores {
		result := "pass"
		switch {
		case s.Error != "":
			result = "error: " + s.Error
		case !s.Passed:
			result = "fail: " + strings.Join(s.Reasons, "; ")
		}
		fmt.Fprintf(&b, "| %d %s | %s %s | %d | %s | %d | %d | %d | %d | %s | $%.2f | %.0fs |\n", s.Eval, s.Name, s.Variant, s.Skill, s.Run, result, s.EvicCalls, s.Refusals, s.ToolCalls, s.Turns, strings.Join(s.FilesChanged, " "), s.CostUSD, s.DurationS)
	}
	return b.String()
}

func freePort() int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

// waitFor polls url until it answers 200, or the deadline passes.
func waitFor(url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		res, err := http.Get(url) //nolint:gosec // a loopback URL this process chose
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("evic demo did not come up at " + url)
}
