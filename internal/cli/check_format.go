package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hungovercoders/evic/internal/check"
	"github.com/hungovercoders/evic/internal/contracts"
	"github.com/hungovercoders/evic/internal/safetext"
)

// The formats check prints its findings in.
const (
	formatText   = "text"
	formatJSON   = "json"
	formatGitHub = "github"
	formatSARIF  = "sarif"
)

// ruleHelp says what each rule reports, for a SARIF log's rule list. A
// rule that is not here is described by its name.
var ruleHelp = map[string]string{
	contracts.RuleUnreadable: "A contract file is not YAML or JSON",
	contracts.RuleVersion:    "A document's AsyncAPI version is not 3",
	contracts.RuleRef:        "A message's $ref leads nowhere",
	contracts.RuleSchema:     "A payload schema does not compile",
	contracts.RuleDuplicate:  "Two messages have one name",
	contracts.RuleNoMessages: "No message with a payload to check an event against",
	contracts.RuleNoPayload:  "A message has no payload, so its events get no verdict",
	contracts.RuleExample:    "An example breaks its message's own schema",
	contracts.RuleBuilt:      "evic mock cannot build a valid payload from the schema",
	check.RuleWhere:          "A where condition evic would refuse",
	check.RuleType:           "A request asks for a type no contract has a message for",
	check.RuleField:          "A condition names a field no message declares",
}

// checkFormat settles the format from --format and --json, which is
// --format json by its older name.
func (a *App) checkFormat(format string, set bool) (string, error) {
	switch format {
	case formatText, formatJSON, formatGitHub, formatSARIF:
	default:
		return "", usagef(CodeFlag, "--format must be text, json, github or sarif, got %q", format)
	}
	switch {
	case a.json && set && format != formatJSON:
		return "", usagef(CodeFlag, "--json is --format json: it cannot be given with --format %s", format)
	case a.json:
		return formatJSON, nil
	case format == formatJSON:
		a.json = true // so an error is the JSON object too
	}
	return format, nil
}

// relative is a finding's file as a pull request knows it: beneath the
// working directory, with forward slashes.
func relative(file string) string {
	if wd, err := os.Getwd(); err == nil {
		if abs, err := filepath.Abs(file); err == nil {
			if rel, err := filepath.Rel(wd, abs); err == nil && filepath.IsLocal(rel) {
				file = rel
			}
		}
	}
	return filepath.ToSlash(file)
}

// GitHub's workflow commands escape what would end a value early.
var (
	commandData     = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	commandProperty = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
)

// printGitHub writes one workflow command per finding, which GitHub
// Actions shows as an annotation on the line, and the summary after.
func (a *App) printGitHub(r checkReport) {
	for _, f := range r.Findings {
		props := "file=" + commandProperty.Replace(safetext.Text(relative(f.File)))
		if f.Line > 0 {
			props += fmt.Sprintf(",line=%d", f.Line)
		}
		props += ",title=" + commandProperty.Replace("evic check: "+f.Rule)
		fmt.Fprintf(a.Stdout, "::%s %s::%s\n", f.Severity, props, commandData.Replace(safetext.Lines(f.Message)))
	}
	fmt.Fprintln(a.Stdout, summary(r))
}

// sarifReport is the findings as a SARIF 2.1.0 log, with a rule for
// each one a finding was reported under.
func sarifReport(r checkReport) map[string]any {
	seen := map[string]bool{}
	results := make([]map[string]any, 0, len(r.Findings))
	for _, f := range r.Findings {
		seen[f.Rule] = true
		physical := map[string]any{"artifactLocation": map[string]any{"uri": relative(f.File)}}
		if f.Line > 0 {
			physical["region"] = map[string]any{"startLine": f.Line}
		}
		results = append(results, map[string]any{
			"ruleId":    f.Rule,
			"level":     f.Severity,
			"message":   map[string]any{"text": f.Message},
			"locations": []any{map[string]any{"physicalLocation": physical}},
		})
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rules := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		help := ruleHelp[id]
		if help == "" {
			help = id
		}
		rules = append(rules, map[string]any{
			"id":               id,
			"shortDescription": map[string]any{"text": help},
			"helpUri":          DocsBase + "cli/#evic-check",
		})
	}
	return map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []any{map[string]any{
			"tool": map[string]any{"driver": map[string]any{
				"name":           "evic",
				"version":        Version,
				"informationUri": strings.TrimRight(DocsBase, "/"),
				"rules":          rules,
			}},
			"results": results,
		}},
	}
}
