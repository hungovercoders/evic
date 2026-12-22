package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// templateRepo is a repository laid out as one that keeps its contract
// beside an OpenAPI document and a data contract, with the CloudEvents
// envelope in a file of its own, and returns its contracts directory.
func templateRepo(t *testing.T) (root, contracts string) {
	t.Helper()
	root = t.TempDir()
	for name, text := range map[string]string{
		".git/HEAD": "ref: refs/heads/main\n",
		"tools/asyncapi/cloudevent.yaml": `CloudEvent:
  type: object
  required: [specversion, id, source, type, time, traceparent]
  properties:
    specversion: {const: "1.0"}
    id: {type: string, minLength: 1}
    source: {const: /beer-catalogue}
    type: {type: string}
    time: {type: string, format: date-time}
    traceparent: {type: string, pattern: "^[0-9a-f]{2}-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$"}
`,
		"specs/contracts/asyncapi.v0.yaml": `asyncapi: 3.0.0
info: {title: Beer catalogue, version: 0.1.0}
channels:
  beers:
    address: beers
    messages:
      beer_created_v1: {$ref: "#/components/messages/beer_created_v1"}
components:
  messages:
    beer_created_v1:
      name: beer_created_v1
      contentType: application/cloudevents+json
      payload:
        allOf:
          - $ref: ../../tools/asyncapi/cloudevent.yaml#/CloudEvent
          - type: object
            required: [data]
            properties:
              type: {const: com.example.beer.created.v1}
              data:
                type: object
                required: [name, abv]
                properties:
                  name: {type: string}
                  abv: {type: number}
`,
		"specs/contracts/openapi.v0.json": `{"openapi":"3.0.3","info":{"title":"Beers","version":"0"},"paths":{}}`,
		"specs/contracts/beers.odcs.yaml": "apiVersion: v3.0.2\nkind: DataContract\nid: beers\n",
		"http/events.http":                "### the beer was created\nGET {{evic}}/v1/events?type=com.example.beer.created.v1&where=data.name:Citra\n\n### a field the contract does not have\nGET {{evic}}/v1/events?type=com.example.beer.created.v1&where=data.strength:5\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root, filepath.Join(root, "specs", "contracts")
}

const beerType = "com.example.beer.created.v1"

// onBus is a CloudEvent as EventBridge delivers it: in detail, with the
// detail-type and source taken from it.
func onBus(id, data, trace string) string {
	return `{"version":"0","id":"outer-` + id + `","detail-type":"` + beerType + `","source":"/beer-catalogue","time":"2026-12-07T10:00:00Z","detail":` +
		`{"specversion":"1.0","id":"` + id + `","source":"/beer-catalogue","type":"` + beerType + `","time":"2026-12-07T10:00:00Z","traceparent":"` + trace + `","data":` + data + `}}`
}

// A contract that describes whole CloudEvents, names its messages after
// what happened and keeps the envelope in another file is read as it
// stands: serve gives each event a verdict.
func TestServeReadsAContractOfCloudEvents(t *testing.T) {
	_, contracts := templateRepo(t)
	url, _, stderr, wait := start(t, "serve", "--contracts", contracts)
	trace := "00-" + strings.Repeat("a", 32) + "-" + strings.Repeat("b", 16) + "-01"
	for _, event := range []string{
		onBus("e-1", `{"name":"Citra","abv":5.2}`, trace),
		onBus("e-2", `{"name":"Citra","abv":"strong"}`, trace),
		onBus("e-3", `{"name":"Citra","abv":5.2}`, "not-a-trace"),
	} {
		if code, body := send(t, "POST", url+"/v1/ingest", event); code != 202 {
			t.Fatalf("ingest: %d %s", code, body)
		}
	}
	var got struct {
		Count  int
		Events []struct {
			ID     string
			Valid  *bool
			Errors []struct{ Path, Message string }
		}
	}
	eventually(t, "the events are queryable", func() bool {
		_, body := send(t, "GET", url+"/v1/events?type="+beerType+"&where=data.name:Citra", "")
		_ = json.Unmarshal([]byte(body), &got)
		return got.Count == 3
	})
	if e := got.Events[0]; e.ID != "e-1" || e.Valid == nil || !*e.Valid || len(e.Errors) != 0 {
		t.Errorf("the valid event: %+v", e)
	}
	if e := got.Events[1]; e.Valid == nil || *e.Valid || len(e.Errors) != 1 || e.Errors[0].Path != "data.abv" {
		t.Errorf("the event with bad data: %+v", e)
	}
	if e := got.Events[2]; e.Valid == nil || *e.Valid || len(e.Errors) != 1 || e.Errors[0].Path != "traceparent" {
		t.Errorf("the event with a bad attribute: %+v", e)
	}
	if code := wait(); code != exitOK {
		t.Errorf("stopping exited %d: %s", code, stderr.String())
	}
	if log := stderr.String(); !strings.Contains(log, "validating: "+beerType+"\n") {
		t.Errorf("the log does not name the type: %s", log)
	}
}

// evic mock publishes such a message as the CloudEvent its contract
// has, attributes and all, so what it publishes holds.
func TestMockPublishesACloudEventAsItsContractHasIt(t *testing.T) {
	_, contracts := templateRepo(t)
	url, _, stderr, wait := start(t, "mock", "--contracts", contracts, "--every", "0")
	code, body := send(t, "POST", url+"/v1/mock", `{"type":"`+beerType+`","data":{"name":"Citra"}}`)
	if code != 200 {
		t.Fatalf("POST /v1/mock: %d %s", code, body)
	}
	for _, want := range []string{`"id":"mock-1","type":"` + beerType + `","source":"/beer-catalogue"`, `"data":{"abv":1,"name":"Citra"}`, `"valid":true,"errors":[]`} {
		if !strings.Contains(body, want) {
			t.Errorf("the published event lacks %s: %s", want, body)
		}
	}
	eventually(t, "the event is queryable, and valid", func() bool {
		_, body = send(t, "GET", url+"/v1/events?type="+beerType, "")
		return strings.Contains(body, `"id":"mock-1"`) && strings.Contains(body, `"valid":true`)
	})
	if code, body := send(t, "GET", url+"/v1/mock", ""); code != 200 || !strings.Contains(body, `{"types":[{"type":"`+beerType+`","data":{"abv":1,"name":"string"},"valid":true,"errors":[]}]}`) {
		t.Errorf("GET /v1/mock: %d %s", code, body)
	}
	if code := wait(); code != exitOK || strings.Contains(stderr.String(), "breaks its own contract") {
		t.Errorf("exit %d: %s", code, stderr.String())
	}
}

// evic check reads the same documents: nothing to say of the contract,
// the other documents beside it are passed over, and a condition is
// held to the event's data.
func TestCheckReadsAContractOfCloudEvents(t *testing.T) {
	root, contracts := templateRepo(t)
	code, stdout, stderr := run(t, "check", "--contracts", contracts)
	if code != exitOK || stdout != "checked 1 document, 1 message: no problems\n" {
		t.Errorf("exit %d\nstdout: %sstderr: %s", code, stdout, stderr)
	}
	code, stdout, _ = run(t, "check", "--contracts", contracts, "-C", filepath.Join(root, "http"))
	if code != exitOK || !strings.Contains(stdout, beerType+" declares no data.strength") || strings.Contains(stdout, "data.name") || strings.Contains(stdout, "no contract has a message") {
		t.Errorf("exit %d\n%s", code, stdout)
	}
}
