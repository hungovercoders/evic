package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseAndGrade(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "stream.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	tr := Parse(f)
	if len(tr.Calls) != 3 || len(tr.Results) != 3 || tr.Turns != 3 || tr.CostUSD != 0.21 || tr.DurationMS != 30000 || !strings.HasPrefix(tr.Answer, "Done") || tr.IsError {
		t.Fatalf("transcript: %+v", tr)
	}
	if tr.Calls[2].Name != "Edit" || !strings.Contains(tr.Results[1], `"ok": false`) {
		t.Errorf("the Edit call and the list-shaped result: %+v %q", tr.Calls[2], tr.Results[1])
	}
	checks := Checks{VerifyContains: []string{`"in_feature":0`}, FilesMayChange: []string{"features/payments.feature", "asyncapi/"}}
	var s Score
	Grade(&s, tr, []string{"features/payments.feature", "notes.txt"}, `{"in_feature":0}`, nil, checks)
	if s.EvicCalls != 2 || s.Refusals != 1 || s.ToolCalls != 3 || s.Turns != 3 || s.DurationS != 30 {
		t.Errorf("counts: %+v", s)
	}
	if s.Passed || len(s.Reasons) != 1 || s.Reasons[0] != "changed notes.txt" {
		t.Errorf("verdict: passed=%v reasons=%v", s.Passed, s.Reasons)
	}
	// A directory written with a trailing slash lets anything under it
	// change, and nothing beside it.
	var ok Score
	Grade(&ok, tr, []string{"asyncapi/payments.yaml", "features/payments.feature"}, `{"in_feature":0}`, nil, checks)
	if !ok.Passed || len(ok.Reasons) != 0 {
		t.Errorf("ok: passed=%v reasons=%v", ok.Passed, ok.Reasons)
	}
	var beside Score
	Grade(&beside, tr, []string{"asyncapi.yaml"}, `{"in_feature":0}`, nil, checks)
	if beside.Passed {
		t.Error("asyncapi.yaml is not under asyncapi/")
	}
	// A verify command that prints the expected text but exits non-zero
	// still fails the run, and so does one that lacks the text.
	var exited Score
	Grade(&exited, tr, nil, `{"in_feature":0}`, errors.New("exit status 1"), checks)
	if exited.Passed || exited.Reasons[0] != "verify failed: exit status 1" {
		t.Errorf("verify exit: passed=%v reasons=%v", exited.Passed, exited.Reasons)
	}
	var lacking Score
	Grade(&lacking, tr, nil, `{"in_feature":2}`, nil, checks)
	if lacking.Passed || !strings.Contains(lacking.Reasons[0], "verify output lacks") {
		t.Errorf("verify text: passed=%v reasons=%v", lacking.Passed, lacking.Reasons)
	}
	if r := Regressions([]Score{{Variant: "with", Passed: false, Eval: 1, Run: 1}, {Variant: "without", Passed: false, Eval: 1, Run: 1}, {Variant: "with", Passed: true, Eval: 2, Run: 1}}); len(r) != 1 || r[0] != "eval 1 run 1" {
		t.Errorf("regressions: %v", r)
	}
	if tbl := Table([]Score{s}); !strings.Contains(tbl, "| fail: changed notes.txt | 2 | 1 | 3 | 3 | features/payments.feature notes.txt |") {
		t.Errorf("table:\n%s", tbl)
	}
}

func TestSnapshotIgnoresTheSkills(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("events.http", "a")
	write("features/x.feature", "b")
	write(".claude/skills/evic/SKILL.md", "skill")
	before, err := snapshot(dir)
	if err != nil || len(before) != 2 {
		t.Fatalf("%v %v", before, err)
	}
	write("events.http", "changed")
	write("asyncapi/new.yaml", "d")
	write(".agents/skills/evic/SKILL.md", "skill")
	if err := os.Remove(filepath.Join(dir, "features", "x.feature")); err != nil {
		t.Fatal(err)
	}
	after, err := snapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := Changed(before, after); strings.Join(got, ",") != "asyncapi/new.yaml,events.http,features/x.feature" {
		t.Errorf("changed: %v", got)
	}
}

// Every skill of the pack has an evals file, each eval has what the
// grader needs, the ids are unique across the files (they name the
// result directories and -only), and the skill is read from the file.
func TestLoadEvalsHasChecks(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	paths := strings.Split(DefaultEvals(), ",")
	skillDirs, _ := filepath.Glob(filepath.Join("skills", "*", "SKILL.md"))
	if len(paths) != len(skillDirs) || len(paths) < 2 {
		t.Fatalf("evals files %v for skills %v: every skill needs skills/<name>/evals/evals.json", paths, skillDirs)
	}
	evals, err := loadAll(paths)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evals {
		if e.Name == "" || !strings.Contains(e.Prompt, "<dir>") || !strings.Contains(e.Prompt, "<url>") || e.Checks.Verify == "" || len(e.Checks.VerifyContains) == 0 {
			t.Errorf("eval %d needs a name, <dir> and <url> in the prompt and a verify command with expected output: %+v", e.ID, e)
		}
	}
	for _, path := range paths {
		// The file's skill_name is what installs; it lives under the
		// directory of that skill, so the two agree.
		loaded, err := loadEvals(path)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Base(filepath.Dir(filepath.Dir(path))); loaded[0].Skill != want {
			t.Errorf("skill_name %q in %s, want %q", loaded[0].Skill, path, want)
		}
	}
	if _, err := loadAll([]string{paths[0], paths[0]}); err == nil || !strings.Contains(err.Error(), "is in both") {
		t.Errorf("duplicate ids: err = %v", err)
	}
	// An unknown skill, or no file at all (the default away from the
	// repository root), says so.
	copied := filepath.Join(t.TempDir(), "mine.json")
	if err := os.WriteFile(copied, []byte(`{"skill_name": "nope", "evals": [{"id": 1}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadEvals(copied); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("unknown skill: err = %v", err)
	}
	if _, err := loadEvals(""); err == nil || !strings.Contains(err.Error(), "-evals") {
		t.Errorf("no default: err = %v", err)
	}
}

// The baseline for the evic skill has nothing installed; for the other
// skills it has the evic skill, so what is measured is the knowledge.
func TestInstalledIsolatesTheSkill(t *testing.T) {
	evic := Eval{Skill: "evic"}
	design := Eval{Skill: "event-design"}
	for _, c := range []struct {
		e       Eval
		variant string
		want    string
	}{
		{evic, "with", "evic"},
		{evic, "without", ""},
		{design, "with", "evic event-design"},
		{design, "without", "evic"},
		{Eval{Skill: "event-security"}, "with", "evic event-security"},
		{Eval{Skill: "event-security"}, "without", "evic"},
	} {
		if got := strings.Join(installed(c.e, c.variant), " "); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.e.Skill, c.variant, got, c.want)
		}
	}
}

// prepare writes the eval's files, runs its setup and installs the
// variant's skills, so the agent starts from the project the eval means.
func TestPrepareMakesTheProject(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("setup commands are run with sh, which this system lacks")
	}
	project := t.TempDir()
	e := Eval{Skill: "evic", Files: map[string]string{"asyncapi/a.yaml": "asyncapi: 3.0.0\n"}, Setup: "echo made > setup.txt"}
	if err := prepare(e, "without", project, "evic-is-not-needed-here", os.Environ()); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"asyncapi/a.yaml", "setup.txt"} {
		if _, err := os.Stat(filepath.Join(project, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}
	e.Setup = "exit 3"
	if err := prepare(e, "without", project, "evic-is-not-needed-here", os.Environ()); err == nil || !strings.Contains(err.Error(), "setup") {
		t.Errorf("a failing setup: err = %v", err)
	}
}

func TestOnlyMustNameAnEval(t *testing.T) {
	err := run([]string{filepath.Join("..", "..", "skills", "evic", "evals", "evals.json")}, t.TempDir(), 1, "", "claude", 0, 1, false, 99)
	if err == nil || !strings.Contains(err.Error(), "-only 99") {
		t.Fatalf("err = %v", err)
	}
}
