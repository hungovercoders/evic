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
