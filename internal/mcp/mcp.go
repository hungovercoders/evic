// Package mcp is a Model Context Protocol server, as much of it as
// serving a few tools takes: initialize, ping, tools/list and
// tools/call, as JSON-RPC 2.0 messages, one to a line over stdio (Serve)
// or one to a request over the streamable HTTP transport (Handler). It is written from
// the specification (modelcontextprotocol.io) rather than on an SDK, in
// keeping with evic's short dependency list.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"slices"
)

// versions are the protocol revisions this server speaks, newest first.
// A client is answered in the one it asked for when that is here, and in
// the newest otherwise, as the specification's negotiation has it.
var versions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// JSON-RPC's error codes.
const (
	codeParse   = -32700
	codeInvalid = -32600
	codeMethod  = -32601
	codeParams  = -32602
)

// Tool is something a client may call.
type Tool struct {
	Name        string
	Title       string
	Description string
	// InputSchema is the JSON Schema of the arguments, an object.
	InputSchema map[string]any
	// ReadOnly says the tool changes nothing, which a client may use to
	// skip asking its user first.
	ReadOnly bool
	// Call runs the tool. A Result with IsError set is a failure the
	// model should see and can act on; a Go error is for arguments that
	// could not be read at all.
	Call func(ctx context.Context, arguments json.RawMessage) (Result, error)
}

// Result is what a tool call returns: Value is sent both as text, which
// every client reads, and as structured content.
type Result struct {
	Value   any
	IsError bool
}

// Server serves Tools to one client.
type Server struct {
	Name, Version string
	// Instructions tell the client's model how the tools fit together.
	Instructions string
	Tools        []Tool
}

type request struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve reads requests from in and writes responses to out until in
// ends or ctx does. Nothing but protocol messages is written to out.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	lines := make(chan []byte)
	failed := make(chan error, 1)
	go func() {
		defer close(lines)
		reader := bufio.NewReaderSize(in, 64<<10)
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) > 1 {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				if err != io.EOF { //nolint:errorlint // ReadBytes returns io.EOF itself
					failed <- err
				}
				return
			}
		}
	}()
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for {
		select {
		case <-ctx.Done():
			return nil
		case line, ok := <-lines:
			if !ok {
				select {
				case err := <-failed:
					return err
				default:
					return nil
				}
			}
			if resp := s.handle(ctx, line); resp != nil {
				if err := enc.Encode(resp); err != nil {
					return err
				}
			}
		}
	}
}

// handle answers one message; nil for a notification, which gets none.
func (s *Server) handle(ctx context.Context, line []byte) *response {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return &response{Version: "2.0", ID: json.RawMessage("null"), Error: &rpcError{codeParse, "the message is not JSON"}}
	}
	if req.ID == nil {
		return nil // notifications/initialized, notifications/cancelled
	}
	resp := &response{Version: "2.0", ID: req.ID}
	if req.Version != "2.0" || req.Method == "" {
		resp.Error = &rpcError{codeInvalid, "not a JSON-RPC 2.0 request"}
		return resp
	}
	switch req.Method {
	case "initialize":
		resp.Result = s.initialize(req.Params)
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": s.list()}
	case "tools/call":
		resp.Result, resp.Error = s.call(ctx, req.Params)
	default:
		resp.Error = &rpcError{codeMethod, "unknown method " + req.Method}
	}
	return resp
}

func (s *Server) initialize(params json.RawMessage) map[string]any {
	var asked struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &asked)
	version := versions[0]
	if slices.Contains(versions, asked.ProtocolVersion) {
		version = asked.ProtocolVersion
	}
	out := map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
	}
	if s.Instructions != "" {
		out["instructions"] = s.Instructions
	}
	return out
}

func (s *Server) list() []map[string]any {
	out := make([]map[string]any, len(s.Tools))
	for i, t := range s.Tools {
		out[i] = map[string]any{
			"name": t.Name, "title": t.Title, "description": t.Description, "inputSchema": t.InputSchema,
			"annotations": map[string]any{"title": t.Title, "readOnlyHint": t.ReadOnly},
		}
	}
	return out
}

func (s *Server) call(ctx context.Context, params json.RawMessage) (any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{codeParams, "tools/call needs a name and arguments"}
	}
	for _, t := range s.Tools {
		if t.Name != p.Name {
			continue
		}
		if len(p.Arguments) == 0 {
			p.Arguments = json.RawMessage("{}")
		}
		result, err := t.Call(ctx, p.Arguments)
		if err != nil {
			return nil, &rpcError{codeParams, err.Error()}
		}
		text, err := json.Marshal(result.Value)
		if err != nil {
			return nil, &rpcError{codeParams, err.Error()}
		}
		out := map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(text)}},
			"isError": result.IsError,
		}
		// Structured content must be an object; anything else is text only.
		if len(text) > 0 && text[0] == '{' {
			out["structuredContent"] = json.RawMessage(text)
		}
		return out, nil
	}
	return nil, &rpcError{codeParams, "unknown tool " + p.Name}
}
