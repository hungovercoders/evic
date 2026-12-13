package check

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hungovercoders/evic/internal/contracts"
)

const contract = `asyncapi: 3.0.0
components:
  messages:
    PaymentSettled:
      payload:
        type: object
        properties:
          paymentId: {type: string}
          items:
            type: array
            items:
              type: object
              properties:
                sku: {type: string}
    PaymentCancelled:
      payload:
        type: object
        properties:
          paymentId: {type: string}
          reason: {type: string}
`

// events is the shape of the file evic init --apic writes: the question
// is filled in by the step phrase.
const events = `@evicUrl = http://127.0.0.1:4010

### An event was published
# @name event-published
# @step a {type} event is published for {field} {value}
POST {{evicUrl}}/v1/events/search
Content-Type: application/json

{
  "type": "{{type}}",
  "where": ["data.{{field}}:{{value}}"],
  "since": "{{evicCursor}}"
}

### None was
# @step no {type} event is published for {field} {value}
POST {{evicUrl}}/v1/events/search
Content-Type: application/json

{"type": "{{type}}", "where": ["data.{{field}}:{{value}}"], "absent": "3s"}

### Have the mock publish one
# @step the service publishes a {type} event with {field} "{value}"
POST {{evicUrl}}/v1/mock
Content-Type: application/json

{"type": "{{type}}", "data": {"{{field}}": "{{value}}"}}

### Something else entirely
GET {{evicUrl}}/v1/health
`

func project(t *testing.T, files map[string]string) (string, *contracts.Set) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set, err := contracts.Parse("contract.yaml", []byte(contract))
	if err != nil {
		t.Fatal(err)
	}
	return dir, set
}

func found(t *testing.T, dir string, set *contracts.Set) (Result, []string) {
	t.Helper()
	res, err := Project(dir, set)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range res.Findings {
		rel, _ := filepath.Rel(dir, f.File)
		got = append(got, fmt.Sprintf("%s:%d %s %s: %s", filepath.ToSlash(rel), f.Line, f.Severity, f.Rule, f.Message))
	}
	return res, got
}

func same(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A request its step phrase fills in is checked where the phrase is
// used: at each step of a feature, with what the step says.
func TestStepsAreCheckedAgainstTheContracts(t *testing.T) {
	dir, set := project(t, map[string]string{
		"events.http": events,
		"features/pay.feature": `Feature: paying
  Scenario: settled
    Given a payment is taken
    Then a PaymentSettled event is published for paymentId "{{paymentId}}"
    And a PaymentSetled event is published for paymentId "p-1"
    And no PaymentSettled event is published for paymentID p-1
    And no PaymentCancelled event is published for reason "changed their mind"
    When the service publishes a Refunded event with paymentId "p-1"
    And the service publishes a PaymentSettled event with amount "10"

  Scenario Outline: any of them
    Then a <type> event is published for <field> "p-1"
`,
		"node_modules/x/skipped.feature": "Then a Nope event is published for a b\n",
		".hidden/skipped.http":           "GET http://x/v1/events?type=Nope\n",
	})
	res, got := found(t, dir, set)
	same(t, got, []string{
		`features/pay.feature:5 warning unknown-type: no contract has a message named "PaymentSetled" (did you mean PaymentSettled?): nothing can match`,
		`features/pay.feature:6 warning unknown-field: PaymentSettled declares no data.paymentID (did you mean paymentId?)`,
		`features/pay.feature:8 error unknown-type: no contract has a message named "Refunded": evic mock answers 400 bad-type`,
		`features/pay.feature:9 warning unknown-field: PaymentSettled declares no data.amount`,
	})
	if res.Requests != 3 || res.Steps != 7 {
		t.Errorf("read %d requests and %d steps, want 3 and 7", res.Requests, res.Steps)
	}
}

// A request written out in full is checked where it is.
func TestLiteralRequestsAreChecked(t *testing.T) {
	dir, set := project(t, map[string]string{
		"own.http": `### by query, over several lines
GET {{evicUrl}}/v1/events
    ?type=PaymentCancelled
    &where=data.items[0].sku:a
    &where=paymentId:p-1
    &where=source:payments-api

### no type: any message will do
GET http://127.0.0.1:4010/v1/events?where=data.reason:x&where=data.items[-1].sku:a&where=data.nope:1

### a value with a colon and an encoded space
GET http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:a%20b:c

### a body
POST http://127.0.0.1:4010/v1/events/search

{"type": "Unheard", "where": ["data.anything:1", "data.x"]}

### a variable where the path should be is left alone
GET http://127.0.0.1:4010/v1/events?where={{condition}}&type={{type}}
`,
	})
	res, got := found(t, dir, set)
	same(t, got, []string{
		`own.http:2 warning unknown-field: PaymentCancelled declares no data.items[0].sku`,
		`own.http:2 error bad-where: where "paymentId:p-1": unknown field "paymentId": a path starts with id, type, source, time or data: evic answers 400 bad-where`,
		`own.http:9 warning unknown-field: no message in the contracts declares data.nope`,
		`own.http:15 warning unknown-type: no contract has a message named "Unheard": nothing can match`,
		`own.http:15 error bad-where: where "data.x": expected <path>:<value>, and there is no colon: evic answers 400 bad-where`,
	})
	if res.Requests != 5 || res.Steps != 0 {
		t.Errorf("read %d requests and %d steps, want 5 and 0", res.Requests, res.Steps)
	}
}

// With no usable contract there is nothing to hold a type or a field
// against, and a condition evic would refuse is still one.
func TestWithoutContractsOnlyTheSyntaxIsChecked(t *testing.T) {
	dir, _ := project(t, map[string]string{"own.http": "GET http://x/v1/events?type=Anything&where=data.a:1&where=nope\n"})
	_, got := found(t, dir, nil)
	same(t, got, []string{`own.http:1 error bad-where: where "nope": unknown field "nope": a path starts with id, type, source, time or data: evic answers 400 bad-where`})
}

func TestPhrase(t *testing.T) {
	p, ok := parsePhrase(`a {type} event is published for {field} "{value}"`)
	if !ok {
		t.Fatal("the phrase did not parse")
	}
	values, ok := p.match(`a "Payment Settled" event is published for paymentId "p 1"`)
	if !ok || values["type"] != "Payment Settled" || values["field"] != "paymentId" || values["value"] != "p 1" {
		t.Errorf("values = %v, %v", values, ok)
	}
	if _, ok := p.match(`a PaymentSettled event is published for paymentId p-1`); ok {
		t.Error(`"{value}" matched a bare word`)
	}
	if _, ok := p.match(`then a PaymentSettled event is published for paymentId "p-1"`); ok {
		t.Error("the phrase matched part of a step")
	}
}

func TestSuggest(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"PaymentSetled", " (did you mean PaymentSettled?)"},
		{"paymentsettled", " (did you mean PaymentSettled?)"},
		{"Refunded", ""},
		{"id", ""}, // too short for a near miss to mean anything
		{"", ""},
	} {
		if got := suggest(c.name, []string{"PaymentSettled", "PaymentCancelled", "ip"}); got != c.want {
			t.Errorf("suggest(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}
