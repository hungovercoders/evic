package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hungovercoders/evic/internal/mcp"
)

const mcpInstructions = `evic catches events and answers questions about them. These tools ask a running "evic serve".

To check that an action published an event: call events with no arguments and keep the cursor; perform the action; then call events with since set to that cursor, the event's type, and where conditions on its payload. An event takes a moment to arrive, so if count is 0, ask again, or pass absent (for example "3s") to have evic watch that long and answer the moment a match turns up.

To check that an action published nothing: the same, with absent set; absent.held is true when nothing matched in the window.

Each event has valid: true or false against its AsyncAPI contract, null when no contract covers its type; errors says why it is false.

When the service that should publish is not there, evic may be running as "evic mock", which makes events from AsyncAPI contracts: call mock with no arguments for the types it can publish, and with a type (and data to lay over the payload) to publish one, which events then finds like any other.`

func (a *App) mcpCmd() *cobra.Command {
	var url, httpAddr, token string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve evic's events to an AI agent as Model Context Protocol tools",
		Long: `mcp is a Model Context Protocol server on stdin and stdout, for an agent
that calls tools rather than running commands. It keeps nothing itself: its
tools ask the evic serve listening at --url, so start that first (or
later; a tool says when it cannot reach it).

  events   the events evic heard, filtered by type, where, since and absent
  health   whether evic is listening, with which adapter and how many it holds
  mock     publish an event through an evic mock, or list what it can publish

The first two only read. "evic mcp install" registers the server in a
project's .mcp.json. --json changes nothing: the protocol is JSON already.

--http serves the same tools over the protocol's streamable HTTP
transport, at /mcp of that address, for an agent on another machine or in
a container. On a loopback address it needs no token; on any other it
must be given one, with --token or in EVIC_MCP_TOKEN, which a client then
sends as a bearer token: whoever can call the tools can read every event
evic holds. It runs until interrupted.`,
		Example: `  evic mcp
  evic mcp --url http://127.0.0.1:4011
  evic mcp install                        # into .mcp.json, for every clone
  evic mcp --http 127.0.0.1:4020          # over HTTP, on this machine
  EVIC_MCP_TOKEN=... evic mcp --http 0.0.0.0:4020
  claude mcp add evic -- evic mcp`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := a.context()
			defer stop()
			if token == "" {
				token = os.Getenv("EVIC_MCP_TOKEN")
			}
			if httpAddr != "" {
				client := &evicClient{base: strings.TrimRight(url, "/"), http: &http.Client{Timeout: 6 * time.Minute}}
				return a.mcpHTTP(ctx, &mcp.Server{Name: "evic", Version: Version, Instructions: mcpInstructions, Tools: client.tools()}, httpAddr, token)
			}
			if cmd.Flags().Changed("token") {
				return usagef(CodeFlag, "--token guards --http, and stdio has nobody else on it: give --http as well")
			}
			in := a.Stdin
			if in == nil {
				in = os.Stdin
			}
			client := &evicClient{base: strings.TrimRight(url, "/"), http: &http.Client{Timeout: 6 * time.Minute}}
			server := &mcp.Server{Name: "evic", Version: Version, Instructions: mcpInstructions, Tools: client.tools()}
			if err := server.Serve(ctx, in, a.Stdout); err != nil {
				return failf(CodeFailure, "mcp: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&url, "url", "http://"+DefaultAddr, "where evic serve is listening")
	cmd.Flags().StringVar(&httpAddr, "http", "", "serve the streamable HTTP transport at /mcp of this host:port, in place of stdin and stdout")
	cmd.Flags().StringVar(&token, "token", "", "with --http, the bearer token a client must send (default $EVIC_MCP_TOKEN); required off the loopback interface")
	cmd.AddCommand(a.mcpInstallCmd())
	return cmd
}

// evicClient asks a running evic serve over its HTTP API, the same
// contract an events.http file uses.
type evicClient struct {
	base string
	http *http.Client
}

func (c *evicClient) tools() []mcp.Tool {
	text := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	return []mcp.Tool{
		{
			Name: "events", Title: "Events evic heard", ReadOnly: true,
			Description: "The events evic has heard, oldest first, with a cursor marking now. Filter by type, by where conditions on any field, and by a cursor from an earlier call; absent turns it into a watch for something that should not happen.",
			InputSchema: map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"type": text("Only events of exactly this type, for example PaymentSettled."),
					"where": map[string]any{
						"type": "array", "items": map[string]any{"type": "string"},
						"description": "Conditions as <path>:<value>, all of which must hold, for example data.paymentId:p-1 or source:payments-api. A path starts with id, type, source, time or data.",
					},
					"since":  text("A cursor from an earlier call: only events heard after it. Omit for every event evic holds."),
					"absent": text("A window such as 3s (at most 5m): watch that long for a match and answer as soon as one exists. absent.held in the answer is true when none did. The error gap means evic was not listening for part of what was asked about, so it cannot say."),
				},
			},
			Call: func(ctx context.Context, arguments json.RawMessage) (mcp.Result, error) {
				var query map[string]json.RawMessage
				if err := json.Unmarshal(arguments, &query); err != nil {
					return mcp.Result{}, errors.New("the arguments must be an object")
				}
				return c.ask(ctx, http.MethodPost, "/v1/events/search", arguments), nil
			},
		},
		{
			Name: "health", Title: "Is evic listening", ReadOnly: true,
			Description: "Whether evic is listening for events yet, with which adapter (webhook, eventbridge, sns, nats, kafka, rabbitmq or cloudflare), its version and how many events it holds. status is ok once events published from now on will be caught, and reconnecting while a lost connection to the bus is being made again.",
			InputSchema: map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{}},
			Call: func(ctx context.Context, _ json.RawMessage) (mcp.Result, error) {
				return c.ask(ctx, http.MethodGet, "/v1/health", nil), nil
			},
		},
		{
			Name: "mock", Title: "Publish an event from a contract",
			Description: "For an evic started as evic mock, which stands in for a service that is not there. With no arguments: the event types it can publish, each with the payload it would send and whether that payload holds to its AsyncAPI contract. With type: publish one event of that type now, and answer with the event as the events tool will show it. It is an error when evic is running as evic serve, which has no contracts to publish from.",
			InputSchema: map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"type": text("The event type to publish, one of those a call with no arguments lists. Omit to list them and publish nothing."),
					"data": map[string]any{
						"type":        "object",
						"description": "Fields to lay over the payload, merged into it key by key, for example {\"paymentId\": \"p-1\"}: the values a test will then look for. Needs type.",
					},
				},
			},
			Call: c.mock,
		},
	}
}

// mock lists what an evic mock can publish, or has it publish one event.
func (c *evicClient) mock(ctx context.Context, arguments json.RawMessage) (mcp.Result, error) {
	var asked map[string]json.RawMessage
	if err := json.Unmarshal(arguments, &asked); err != nil {
		return mcp.Result{}, errors.New("the arguments must be an object")
	}
	method, body := http.MethodPost, []byte(arguments)
	if _, publish := asked["type"]; !publish {
		if _, stray := asked["data"]; stray {
			return mcp.Result{IsError: true, Value: map[string]any{"error": map[string]any{
				"code": "bad-type", "param": "type", "message": "data was given without type: name the event type to publish",
			}}}, nil
		}
		method, body = http.MethodGet, nil
	}
	result := c.ask(ctx, method, "/v1/mock", body)
	// An evic serve has no such route: say what would have one, not
	// which routes there are.
	var refused struct {
		Error struct{ Code string }
	}
	if raw, _ := result.Value.(json.RawMessage); result.IsError && json.Unmarshal(raw, &refused) == nil && refused.Error.Code == "not-found" {
		result.Value = map[string]any{"error": map[string]any{
			"code":    "not-a-mock",
			"message": fmt.Sprintf("evic at %s is not running as a mock, so it has no contracts to publish from: start it with evic mock --contracts <dir>", c.base),
		}}
	}
	return result, nil
}

// ask makes one request and returns evic's answer as it gave it. A 4xx is
// evic refusing the question, which the model can correct; not reaching
// evic at all is E205.
func (c *evicClient) ask(ctx context.Context, method, path string, body []byte) mcp.Result {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return unreachable(c.base, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return unreachable(c.base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	var answer map[string]any
	if err != nil || json.Unmarshal(raw, &answer) != nil {
		return unreachable(c.base, fmt.Errorf("%s answered %s with something that is not evic's JSON", c.base, resp.Status))
	}
	// 503 from /v1/health is it saying "starting" or "reconnecting": an
	// answer, not a failure. From the events it is evic unable to say
	// that nothing was published, which is one.
	answered := resp.StatusCode < 400 || (path == "/v1/health" && resp.StatusCode == http.StatusServiceUnavailable)
	return mcp.Result{Value: json.RawMessage(raw), IsError: !answered}
}

func unreachable(base string, err error) mcp.Result {
	entry, _ := Lookup(CodeServer)
	return mcp.Result{IsError: true, Value: map[string]any{
		"error": fmt.Sprintf("evic is not reachable at %s: %v", base, err),
		"code":  entry.Code, "hint": entry.Hint, "docs": entry.Code.URL(),
	}}
}
