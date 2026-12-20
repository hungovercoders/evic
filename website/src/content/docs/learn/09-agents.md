---
title: "Lesson 9: Work with agents"
description: "Lesson 9: give an AI agent evic through MCP, brief it with the Agent Skills, and read the errors a script or an agent can act on."
---
**Goal.** Hand evic to an AI agent: the tools to ask it with, the
briefing that says when to, and errors it can act on.

## You will need

- `evic demo` running ([lesson 1](01-what-is-evic.md)) and `jq`

## Steps

### 1. Give an agent the tools

`evic mcp` is a [Model Context Protocol](https://modelcontextprotocol.io/)
server: it gives an AI agent three tools, `events`, `health` and `mock`,
which ask a running evic over the same HTTP API you have used since
lesson 1. An MCP client starts it for you:

```sh
claude mcp add evic -- evic mcp
```

It speaks JSON on its input and output, so you can also see exactly what
an agent sees. This asks the `events` tool which payments settled, and
then for the question from [lesson 4](04-absent.md): that no payment
failed in the next two seconds.

<!-- learn -->
```sh
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"events","arguments":{"type":"PaymentSettled"}}}' \
  '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"events","arguments":{"type":"PaymentFailed","absent":"2s"}}}' \
  | evic mcp | jq -c 'select(.id > 1) | .result.structuredContent | {heard: (.count > 0), absent}'
```

```json
{"heard":true,"absent":null}
{"heard":false,"absent":{"window":"2s","held":true}}
```

The arguments are the parameters of `/v1/events`, and the answer is the
one `curl` got: `count`, `cursor`, `events`, and `absent` with `held`
when a window was asked for. Nothing here is new, which is the point:
the agent asks the same evic the same questions.

### 2. Read a tool's refusal

The third tool, `mock`, publishes an event from a contract
([lesson 8](08-mock.md)). The demo is not a mock, so ask it anyway and
see what an agent gets back when a tool cannot do what it was asked:

<!-- learn -->
```sh
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mock","arguments":{"type":"OrderPlaced"}}}' \
  | evic mcp | jq -c 'select(.id == 2) | .result | {isError, error: .structuredContent.error}'
```

```json
{"isError":true,"error":{"code":"not-a-mock","message":"evic at http://127.0.0.1:4010 is not running as a mock, so it has no contracts to publish from: start it with evic mock --contracts <dir>"}}
```

A tool error, not a crash: `isError`, a code to branch on, and a message
that says what to do next. A bad `where` comes back the same way,
carrying evic's own error body, so the agent can correct the call and
try again.

### 3. Brief the agent

A tool is no use to an agent that does not know when to reach for it.
`evic init --agents` sets a project up in one command. It writes the
Agent Skills into it, short briefs the agent reads when the task calls
for one: `evic` on what evic is for and how to ask it, `event-design` on
designing events and `event-security` on securing them. And it
registers the MCP server in `.mcp.json`, so every agent that opens the
project gets the tools without being told the command:

<!-- learn -->
```sh
mkdir -p project
evic init --agents -C project >/dev/null
ls project/.claude/skills
jq -c .mcpServers.evic project/.mcp.json
```

```
event-design
event-security
evic
{"args":["mcp"],"command":"evic"}
```

Run it again and nothing is overwritten: a skill you have edited and
the other servers in `.mcp.json` are kept. `evic skill install` and
`evic mcp install` are its two halves, for when you want only one.

### 4. Errors a script can act on

Every command but the full-screen `evic ui` takes `--json`, and every
error carries a stable code, a hint and a link, on stderr. `evic mock`
with no contracts is a mistake in how it was asked:

<!-- learn -->
```sh
evic mock --json 2>&1 | jq -c '{code, exit}'
```

```json
{"code":"E102","exit":2}
```

Exit `2` is a mistake in how evic was asked, `1` is evic failing at what
it was asked, `0` is success. An agent or a pipeline branches on the
code, not on the wording of a message.

## Checkpoint

The `health` tool reaches the demo through the server an agent would
use:

<!-- learn -->
```sh
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"health","arguments":{}}}' \
  | evic mcp | jq -c 'select(.id == 2) | .result.structuredContent.status'
```

```
"ok"
```

## Exercise

Another agent on the team uses Cursor, which reads `.cursor/mcp.json`.
Register evic's server there too, without touching `.mcp.json`.

<details>
<summary>Solution</summary>

```sh
evic mcp install project --to .cursor/mcp.json
jq -c .mcpServers.evic project/.cursor/mcp.json
```

```
wrote project/.cursor/mcp.json
{"args":["mcp"],"command":"evic"}
```

`--to` names another file of the same shape beneath the project, and can
be repeated. Every other server already in that file is kept.

</details>

## Where next

That is the course. From here:

- [The cookbook](../cookbook.md), for recipes
- [For agents and scripts](../agents.md), the contract in full: exit
  codes, `--json` shapes, MCP over HTTP and the schemas
- [The cheat sheet](../cheatsheet.md), evic on one page
