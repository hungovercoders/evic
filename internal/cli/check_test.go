package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const example = "../../examples/payments"

// The example project is what a clean check looks like, warnings
// included: CI holds it to that.
func TestCheckOfTheExampleIsClean(t *testing.T) {
	code, stdout, stderr := run(t, "check", "--contracts", filepath.Join(example, "asyncapi"), "-C", example, "--strict")
	if code != exitOK || stderr != "" || stdout != "checked 1 document, 2 messages, 5 requests, 11 steps: no problems\n" {
		t.Errorf("exit %d\nstdout: %sstderr: %s", code, stdout, stderr)
	}
	code, stdout, _ = run(t, "check", "--contracts", filepath.Join(example, "asyncapi"), "--json")
	var out map[string]any
	if err := json.Unmarshal([]byte(stdout), &out); err != nil || code != exitOK {
		t.Fatalf("exit %d: %s", code, stdout)
	}
	if out["ok"] != true || out["documents"] != 1.0 || len(out["findings"].([]any)) != 0 || len(out["messages"].([]any)) != 2 {
		t.Errorf("the report: %s", stdout)
	}
	if _, has := out["requests"]; has {
		t.Error("requests reported without a project to read them from")
	}
}

// broken writes contracts with one error and a project with one warning.
func broken(t *testing.T, exampleValue string) (contracts, project string) {
	t.Helper()
	dir := t.TempDir()
	contracts = filepath.Join(dir, "asyncapi")
	_ = os.Mkdir(contracts, 0o750)
	doc := `asyncapi: 3.0.0
components:
  messages:
    PaymentSettled:
      payload:
        type: object
        properties:
          paymentId: {type: string}
      examples:
        - payload: {paymentId: ` + exampleValue + `}
`
	_ = os.WriteFile(filepath.Join(contracts, "payments.yaml"), []byte(doc), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "own.http"), []byte("GET http://x/v1/events?type=PaymentSetled\n"), 0o600)
	return contracts, dir
}

func TestCheckReportsWhatItFinds(t *testing.T) {
	contracts, project := broken(t, "7")
	code, stdout, stderr := run(t, "check", "--contracts", contracts, "-C", project)
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	want := []string{
		filepath.Join(contracts, "payments.yaml") + `:10: error: example 1 of PaymentSettled breaks its own schema: data.paymentId: type: 7 has type "integer", want "string" (bad-example)`,
		filepath.Join(project, "own.http") + `:1: warning: no contract has a message named "PaymentSetled" (did you mean PaymentSettled?): nothing can match (unknown-type)`,
		"checked 1 document, 1 message, 1 request, 0 steps: 1 error and 1 warning",
	}
	if code != exitFailure || strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("exit %d:\n%s\nwant:\n%s", code, stdout, strings.Join(want, "\n"))
	}
	if !strings.Contains(stderr, "check found 1 error and 1 warning") || !strings.Contains(stderr, "E206") {
		t.Errorf("stderr: %s", stderr)
	}

	code, stdout, _ = run(t, "check", "--contracts", contracts, "-C", project, "--json")
	var out struct {
		OK               bool
		Errors, Warnings int
		Requests, Steps  *int
		Findings         []struct {
			File, Severity, Rule, Message string
			Line                          int
		}
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil || code != exitFailure {
		t.Fatalf("exit %d: %s", code, stdout)
	}
	if out.OK || out.Errors != 1 || out.Warnings != 1 || out.Requests == nil || *out.Requests != 1 || len(out.Findings) != 2 ||
		out.Findings[0].Rule != "bad-example" || out.Findings[0].Line != 10 || out.Findings[1].Severity != "warning" {
		t.Errorf("the report: %s", stdout)
	}
}

// A warning alone fails only when --strict says so.
func TestCheckStrict(t *testing.T) {
	contracts, project := broken(t, "p-1")
	if code, stdout, _ := run(t, "check", "--contracts", contracts, "-C", project); code != exitOK || !strings.HasSuffix(stdout, ": 1 warning\n") {
		t.Errorf("exit %d: %s", code, stdout)
	}
	code, _, stderr := run(t, "check", "--contracts", contracts, "-C", project, "--strict")
	if code != exitFailure || !strings.Contains(stderr, "check found 1 warning") {
		t.Errorf("exit %d: %s", code, stderr)
	}
}

func TestCheckUsage(t *testing.T) {
	contracts, project := broken(t, "p-1")
	for name, args := range map[string][]string{
		"no contracts":           {"check"},
		"contracts not there":    {"check", "--contracts", filepath.Join(project, "nope")},
		"a project not there":    {"check", "--contracts", contracts, "-C", filepath.Join(project, "nope")},
		"an argument it has not": {"check", "--contracts", contracts, "extra"},
	} {
		if code, stdout, _ := run(t, args...); code != exitUsage || stdout != "" {
			t.Errorf("%s: exit %d, stdout %q", name, code, stdout)
		}
	}
}

// --format github and sarif carry the same findings to a pull request
// and to code scanning; neither changes the exit code.
func TestCheckFormats(t *testing.T) {
	contracts, project := broken(t, "7")
	clean, err := filepath.Abs(filepath.Join(example, "asyncapi"))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(contracts))

	code, stdout, stderr := run(t, "check", "--contracts", contracts, "-C", project, "--format", "github")
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if code != exitFailure || len(lines) != 3 || !strings.Contains(stderr, "E206") {
		t.Fatalf("exit %d:\n%s%s", code, stdout, stderr)
	}
	if !strings.HasPrefix(lines[0], "::error file=asyncapi/payments.yaml,line=10,title=evic check%3A bad-example::example 1 of PaymentSettled") {
		t.Errorf("the error: %s", lines[0])
	}
	if !strings.HasPrefix(lines[1], "::warning file=own.http,line=1,title=evic check%3A unknown-type::") {
		t.Errorf("the warning: %s", lines[1])
	}
	if lines[2] != "checked 1 document, 1 message, 1 request, 0 steps: 1 error and 1 warning" {
		t.Errorf("the summary: %s", lines[2])
	}

	code, stdout, _ = run(t, "check", "--contracts", contracts, "-C", project, "--format", "sarif")
	var log struct {
		Version string
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name  string
					Rules []struct{ ID string }
				}
			}
			Results []struct {
				RuleID, Level string
				Message       struct{ Text string }
				Locations     []struct {
					PhysicalLocation struct {
						ArtifactLocation struct{ URI string }
						Region           struct{ StartLine int }
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(stdout), &log); err != nil || code != exitFailure {
		t.Fatalf("exit %d: %v\n%s", code, err, stdout)
	}
	if log.Version != "2.1.0" || len(log.Runs) != 1 || log.Runs[0].Tool.Driver.Name != "evic" {
		t.Fatalf("the log: %s", stdout)
	}
	run0 := log.Runs[0]
	if len(run0.Tool.Driver.Rules) != 2 || run0.Tool.Driver.Rules[0].ID != "bad-example" || run0.Tool.Driver.Rules[1].ID != "unknown-type" {
		t.Errorf("the rules: %+v", run0.Tool.Driver.Rules)
	}
	if len(run0.Results) != 2 {
		t.Fatalf("the results: %s", stdout)
	}
	first := run0.Results[0]
	where := first.Locations[0].PhysicalLocation
	if first.RuleID != "bad-example" || first.Level != "error" || where.ArtifactLocation.URI != "asyncapi/payments.yaml" || where.Region.StartLine != 10 {
		t.Errorf("the first result: %+v", first)
	}

	// A clean check is an empty log, and nothing but the summary.
	if code, stdout, _ := run(t, "check", "--contracts", clean, "--format", "sarif"); code != exitOK || !strings.Contains(stdout, `"results": []`) || !strings.Contains(stdout, `"rules": []`) {
		t.Errorf("a clean sarif: exit %d %s", code, stdout)
	}
	if code, stdout, _ := run(t, "check", "--contracts", clean, "--format", "github"); code != exitOK || stdout != "checked 1 document, 2 messages: no problems\n" {
		t.Errorf("a clean github: exit %d %s", code, stdout)
	}

	// --format json is --json, errors included; the two cannot disagree.
	code, stdout, stderr = run(t, "check", "--contracts", contracts, "--format", "json")
	if code != exitFailure || !strings.Contains(stdout, `"ok": false`) || !strings.HasPrefix(strings.TrimSpace(stderr), "{") {
		t.Errorf("--format json: exit %d %s %s", code, stdout, stderr)
	}
	if code, _, _ := run(t, "check", "--contracts", contracts, "--json", "--format", "json"); code != exitFailure {
		t.Errorf("--json --format json: exit %d", code)
	}
	for _, args := range [][]string{
		{"check", "--contracts", contracts, "--format", "xml"},
		{"check", "--contracts", contracts, "--json", "--format", "sarif"},
	} {
		if code, _, stderr := run(t, args...); code != exitUsage || !strings.Contains(stderr, "E101") {
			t.Errorf("%v: exit %d %s", args, code, stderr)
		}
	}
}

// What a message says cannot end a workflow command early.
func TestGitHubCommandsAreEscaped(t *testing.T) {
	if got := commandData.Replace("50%\nmore"); got != "50%25%0Amore" {
		t.Error(got)
	}
	if got := commandProperty.Replace("a,b:c"); got != "a%2Cb%3Ac" {
		t.Error(got)
	}
}

// What a finding quotes is the project's own words, and the project may
// be someone else's: nothing in them reaches the terminal as a control
// character.
func TestCheckPrintsNoControlCharacters(t *testing.T) {
	contracts, project := broken(t, "p-1")
	_ = os.WriteFile(filepath.Join(project, "own.http"), []byte("GET http://x/v1/events?type=Evil%1B%5B2J%07\n"), 0o600)
	for _, format := range []string{"text", "github"} {
		code, stdout, _ := run(t, "check", "--contracts", contracts, "-C", project, "--format", format)
		if code != exitOK || !strings.Contains(stdout, "Evil") || strings.ContainsAny(stdout, "\x1b\x07") {
			t.Errorf("%s: exit %d: %q", format, code, stdout)
		}
	}
}
