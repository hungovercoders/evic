package contracts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// broken is a document with one of each thing Lint reports of a message.
const broken = `asyncapi: 3.0.0
channels:
  c:
    messages:
      Gone:
        $ref: "#/components/messages/Nope"
      Settled:
        $ref: "#/components/messages/PaymentSettled"
components:
  messages:
    PaymentSettled:
      payload:
        type: object
        properties:
          paymentId: {type: string, pattern: "^p-"}
      examples:
        - payload: {paymentId: p-1}
        - payload: {paymentId: 7}
    Silent:
      summary: nothing to check
    Patterned:
      payload:
        type: object
        required: [id]
        properties:
          id: {type: array, minItems: 2, uniqueItems: true, items: {type: string, pattern: "^x-[0-9]+$"}}
    Broken:
      payload:
        type: 12
`

func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Lint reports every problem in a directory, each with its line, where
// Load would have stopped at the first.
func TestLintReportsEveryProblem(t *testing.T) {
	dir := write(t, map[string]string{
		"a.yaml":    broken,
		"old.yaml":  "asyncapi: 2.6.0\n",
		"c.json":    "{nope",
		"other.yml": "kind: something else\n",
	})
	set, documents, findings, err := Lint(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range findings {
		got = append(got, fmt.Sprintf("%s:%d %s %s", filepath.Base(f.File), f.Line, f.Severity, f.Rule))
	}
	want := []string{
		"a.yaml:5 error bad-ref",
		"a.yaml:18 error bad-example",
		"a.yaml:19 warning no-payload",
		"a.yaml:21 warning example-needed",
		"a.yaml:27 error bad-schema",
		"c.json:1 error unreadable",
		"old.yaml:1 error asyncapi-version",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if documents != 1 {
		t.Errorf("documents = %d, want the one AsyncAPI 3 document", documents)
	}
	// What could be used still is: the rest of a check goes on from it.
	if types := strings.Join(set.Types(), " "); types != "Patterned PaymentSettled" {
		t.Errorf("Types() = %q", types)
	}
	if _, err := Load(dir); err == nil {
		t.Error("Load accepted what Lint found errors in")
	}
}

func TestLintOfGoodContractsFindsNothing(t *testing.T) {
	_, documents, findings, err := Lint("testdata")
	if err != nil || documents != 2 {
		t.Fatalf("documents = %d, err = %v", documents, err)
	}
	for _, f := range findings {
		if f.Severity == Error {
			t.Errorf("an error in contracts Load accepts: %+v", f)
		}
	}
}

func TestLintTwoMessagesOfOneName(t *testing.T) {
	doc := "asyncapi: 3.0.0\ncomponents:\n  messages:\n    %s:\n      name: Same\n      payload: {type: object}\n"
	dir := write(t, map[string]string{"a.yaml": fmt.Sprintf(doc, "A"), "b.yaml": fmt.Sprintf(doc, "B")})
	_, _, findings, err := Lint(dir)
	if err != nil || len(findings) != 1 || findings[0].Rule != RuleDuplicate || filepath.Base(findings[0].File) != "b.yaml" || findings[0].Line != 4 {
		t.Errorf("findings = %+v, err = %v", findings, err)
	}
}

func TestLintNothingToCheck(t *testing.T) {
	dir := write(t, map[string]string{"notes.yaml": "kind: other\n"})
	_, _, findings, err := Lint(dir)
	if err != nil || len(findings) != 1 || findings[0].Rule != RuleNoMessages || findings[0].Severity != Error {
		t.Errorf("findings = %+v, err = %v", findings, err)
	}
	if _, _, _, err := Lint(filepath.Join(dir, "nope")); err == nil {
		t.Error("a directory that is not there was read")
	}
}

func TestDeclares(t *testing.T) {
	set, err := Parse("doc.yaml", []byte(`asyncapi: 3.0.0
components:
  messages:
    Order:
      payload:
        allOf:
          - $ref: "#/components/schemas/Base"
          - type: object
            properties:
              items:
                type: array
                items:
                  type: object
                  properties:
                    sku: {type: string}
              extra:
                type: object
                additionalProperties: true
              anything: {}
              either:
                oneOf:
                  - type: object
                    properties: {card: {type: string}}
                  - type: object
                    properties: {iban: {type: string}}
    Loose:
      payload: {type: object}
  schemas:
    Base:
      type: object
      properties:
        orderId: {type: string}
`))
	if err != nil {
		t.Fatal(err)
	}
	key := func(names ...string) []Step {
		var out []Step
		for _, n := range names {
			out = append(out, Step{Key: n, Index: n == "[]"})
		}
		return out
	}
	cases := []struct {
		typ  string
		path []Step
		want Answer
		near string
	}{
		{"Order", key("orderId"), Declared, ""},
		{"Order", key("orderID"), Undeclared, "anything either extra items orderId"},
		{"Order", key("orderId", "deeper"), Undeclared, ""}, // a string has nothing beneath it
		{"Order", key("items", "[]", "sku"), Declared, ""},
		{"Order", key("items", "[]", "skew"), Undeclared, "sku"},
		{"Order", key("items", "sku"), Undeclared, ""}, // an array has no keys
		{"Order", key("orderId", "[]"), Undeclared, ""},
		{"Order", key("extra", "whatever"), Open, ""},
		{"Order", key("anything", "at", "all"), Open, ""},
		{"Order", key("either", "iban"), Declared, ""},
		{"Order", key("either", "bic"), Undeclared, "card iban"},
		{"Loose", key("whatever"), Open, ""},
		{"Unknown", key("whatever"), Open, ""},
	}
	for _, c := range cases {
		got, near := set.Declares(c.typ, c.path)
		if got != c.want || strings.Join(near, " ") != c.near {
			t.Errorf("Declares(%s, %v) = %v %v, want %v [%s]", c.typ, c.path, got, near, c.want, c.near)
		}
	}
	if !set.Knows("Order") || set.Knows("Unknown") || (*Set)(nil).Knows("Order") {
		t.Error("Knows")
	}
}
