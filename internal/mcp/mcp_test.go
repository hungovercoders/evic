package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func serve(t *testing.T, s *Server, lines ...string) []map[string]any {
	t.Helper()
	var out strings.Builder
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("the server wrote a line that is not JSON: %s", line)
		}
		got = append(got, msg)
	}
	return got
}

func echo() *Server {
	return &Server{Name: "evic", Version: "1.2.3", Instructions: "how", Tools: []Tool{{
		Name: "echo", Title: "Echo", Description: "says it back", ReadOnly: true,
		InputSchema: map[string]any{"type": "object"},
		Call: func(_ context.Context, args json.RawMessage) (Result, error) {
			var in struct {
				Say  string
				Fail bool
			}
			if err := json.Unmarshal(args, &in); err != nil {
				return Result{}, errors.New("the arguments are not an object")
			}
			return Result{Value: map[string]any{"said": in.Say}, IsError: in.Fail}, nil
		},
	}}}
}

func TestInitializeNegotiatesTheVersion(t *testing.T) {
	got := serve(t, echo(),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		`{"jsonrpc":"2.0","id":"p","method":"ping"}`)
	if len(got) != 3 {
		t.Fatalf("%d answers, want 3: a notification gets none: %v", len(got), got)
	}
	first := got[0]["result"].(map[string]any)
	if first["protocolVersion"] != "2025-03-26" || first["instructions"] != "how" {
		t.Errorf("initialize: %v", first)
	}
	if info := first["serverInfo"].(map[string]any); info["name"] != "evic" || info["version"] != "1.2.3" {
		t.Errorf("serverInfo: %v", info)
	}
	if _, ok := first["capabilities"].(map[string]any)["tools"]; !ok {
		t.Errorf("no tools capability: %v", first)
	}
	if v := got[1]["result"].(map[string]any)["protocolVersion"]; v != versions[0] {
		t.Errorf("an unknown version was answered with %v, want the newest", v)
	}
	if got[2]["id"] != "p" || len(got[2]["result"].(map[string]any)) != 0 {
		t.Errorf("ping: %v", got[2])
	}
}

func TestToolsListAndCall(t *testing.T) {
	got := serve(t, echo(),
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{"say":"hi"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"fail":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo"}}`)
	tool := got[0]["result"].(map[string]any)["tools"].([]any)[0].(map[string]any)
	if tool["name"] != "echo" || tool["description"] != "says it back" || tool["annotations"].(map[string]any)["readOnlyHint"] != true {
		t.Errorf("tools/list: %v", tool)
	}
	ok := got[1]["result"].(map[string]any)
	if ok["isError"] != false || ok["content"].([]any)[0].(map[string]any)["text"] != `{"said":"hi"}` ||
		ok["structuredContent"].(map[string]any)["said"] != "hi" {
		t.Errorf("tools/call: %v", ok)
	}
	if got[2]["result"].(map[string]any)["isError"] != true {
		t.Errorf("a failing tool: %v", got[2])
	}
	if got[3]["error"] != nil {
		t.Errorf("a call with no arguments: %v", got[3])
	}
}

func TestRefusals(t *testing.T) {
	got := serve(t, echo(),
		`not json`,
		`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"nope"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":[1]}}`,
		`{"jsonrpc":"1.0","id":4,"method":"ping"}`)
	want := []float64{codeParse, codeMethod, codeParams, codeParams, codeInvalid}
	if len(got) != len(want) {
		t.Fatalf("%d answers, want %d: %v", len(got), len(want), got)
	}
	for i, code := range want {
		if e, _ := got[i]["error"].(map[string]any); e == nil || e["code"] != code {
			t.Errorf("message %d: %v, want error %v", i, got[i], code)
		}
	}
}
