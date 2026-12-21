package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/internal/check"
	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/safetext"
)

func (a *App) checkCmd() *cobra.Command {
	var (
		contractsDir, dir, format string
		strict                    bool
	)
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Read the contracts, and what a project asks of evic, and say what is wrong before anything runs",
		Long: `check reads the AsyncAPI 3 documents under --contracts as serve does, but
goes on past the first thing wrong and reports each, with its file and line:
a document that is not YAML or JSON, a version other than 3, a $ref that
leads nowhere, a payload schema that does not compile, two messages of one
name, and an example that breaks its own schema. It warns of a message
with no payload, whose events get no verdict, and of a schema evic mock
cannot build a valid payload from.

With -C it also reads the project there: the requests to evic's API in its
.http files, and the steps of its .feature files that fill them in. It
reports a where condition evic would refuse, and warns of a type no
contract has a message for and of a field no message declares. Those two
are how a test goes wrong quietly: "a PaymentSetled event is published"
times out, and "no PaymentSetled event is published" passes for ever.

Nothing is listened to and nothing is sent. It exits 0 when there are no
errors, and 1 when there are; --strict makes a warning count as well.

--format says how the findings are printed:

  text    file:line: severity: message (rule), the default
  json    one object, the same as --json
  github  workflow commands, which GitHub Actions shows on the pull request
  sarif   SARIF 2.1.0, for a code scanning upload`,
		Example: `  evic check --contracts ./asyncapi
  evic check --contracts ./asyncapi -C .          # and the requests and features here
  evic check --contracts ./asyncapi -C . --strict # in CI: a warning fails too
  evic check --contracts ./asyncapi --json | jq '.findings[] | select(.severity == "error")'
  evic check --contracts ./asyncapi -C . --format github   # in a GitHub Actions step
  evic check --contracts ./asyncapi --format sarif > evic.sarif`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			format, err := a.checkFormat(format, cmd.Flags().Changed("format"))
			if err != nil {
				return err
			}
			if contractsDir == "" {
				return usagef(CodeContracts, "--contracts: evic check reads AsyncAPI documents, and was given none")
			}
			set, documents, findings, err := contracts.Lint(contractsDir)
			if err != nil {
				return usagef(CodeContracts, "--contracts: %v", err)
			}
			report := checkReport{Documents: documents, Messages: set.Types(), Findings: findings}
			if dir != "" {
				if info, err := os.Stat(dir); err != nil || !info.IsDir() {
					return usagef(CodeFlag, "-C %s is not a directory", dir)
				}
				res, err := check.Project(dir, set)
				if err != nil {
					return failf(CodeFailure, "%w", err)
				}
				report.Requests, report.Steps = &res.Requests, &res.Steps
				report.Findings = append(report.Findings, res.Findings...)
			}
			return a.checked(report, strict, format)
		},
	}
	cmd.Flags().StringVar(&contractsDir, "contracts", "", "directory of AsyncAPI 3 documents to check")
	cmd.Flags().StringVarP(&dir, "dir", "C", "", "also check the .http and .feature files of the project in this directory against the contracts")
	cmd.Flags().BoolVar(&strict, "strict", false, "exit 1 when there are warnings, not only errors")
	cmd.Flags().StringVarP(&format, "format", "f", formatText, "how the findings are printed: text, json, github or sarif")
	return cmd
}

// checkReport is what check --json prints.
type checkReport struct {
	OK        bool                `json:"ok"`
	Errors    int                 `json:"errors"`
	Warnings  int                 `json:"warnings"`
	Documents int                 `json:"documents"`
	Messages  []string            `json:"messages"`
	Requests  *int                `json:"requests,omitempty"`
	Steps     *int                `json:"steps,omitempty"`
	Findings  []contracts.Finding `json:"findings"`
}

// checked prints the report and decides the exit code.
func (a *App) checked(r checkReport, strict bool, format string) error {
	for _, f := range r.Findings {
		if f.Severity == contracts.Error {
			r.Errors++
		} else {
			r.Warnings++
		}
	}
	r.OK = r.Errors == 0 && (!strict || r.Warnings == 0)
	if r.Findings == nil {
		r.Findings = []contracts.Finding{}
	}
	if r.Messages == nil {
		r.Messages = []string{}
	}
	switch format {
	case formatJSON:
		if err := a.writeJSON(r); err != nil {
			return err
		}
	case formatSARIF:
		if err := a.writeJSON(sarifReport(r)); err != nil {
			return err
		}
	case formatGitHub:
		a.printGitHub(r)
	default:
		a.printChecked(r)
	}
	if r.OK {
		return nil
	}
	return failf(CodeCheck, "check found %s", tally(r.Errors, r.Warnings))
}

func (a *App) printChecked(r checkReport) {
	for _, f := range r.Findings {
		where := f.File
		if f.Line > 0 {
			where = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		// A file's name and a message are words from the project that was
		// checked, which may not be one's own.
		fmt.Fprintf(a.Stdout, "%s: %s: %s (%s)\n", safetext.Text(where), f.Severity, safetext.Text(f.Message), f.Rule)
	}
	fmt.Fprintln(a.Stdout, summary(r))
}

// summary is the last line of a report: what was read and what of it.
func summary(r checkReport) string {
	read := []string{plural(r.Documents, "document"), plural(len(r.Messages), "message")}
	if r.Requests != nil {
		read = append(read, plural(*r.Requests, "request"), plural(*r.Steps, "step"))
	}
	verdict := "no problems"
	if len(r.Findings) > 0 {
		verdict = tally(r.Errors, r.Warnings)
	}
	return fmt.Sprintf("checked %s: %s", strings.Join(read, ", "), verdict)
}

func tally(errors, warnings int) string {
	switch {
	case warnings == 0:
		return plural(errors, "error")
	case errors == 0:
		return plural(warnings, "warning")
	}
	return plural(errors, "error") + " and " + plural(warnings, "warning")
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
