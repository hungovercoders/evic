---
title: "Lesson 8: Mock a publisher, and work with agents"
description: "Lesson 8: publish events made from an AsyncAPI contract with evic mock, and give an AI agent evic through MCP, the Agent Skills and errors it can read."
---
**Goal.** Publish the events a service *will* publish, before it exists,
and hand evic to an AI agent.

## You will need

- evic installed, `curl` and `jq`
- The `asyncapi` directory from [lesson 5](05-contracts.md). If you do
  not have it, step 2 of that lesson writes it.
- A free port, 4011

## Steps

### 1. Start a mock

The service that publishes `OrderPlaced` is not written yet, but its
contract is. `evic mock` is `evic serve` with a publisher made from that
contract. In a second terminal:

<!-- learn:background http://127.0.0.1:4011/v1/health -->
```sh
evic mock --contracts ./asyncapi --every 0 --addr 127.0.0.1:4011
```

```
evic dev listening on http://127.0.0.1:4011 (webhook adapter)
validating: OrderPlaced
mock: publishes when asked, made from the contracts. To ask for one:
  curl -d '{"type":"OrderPlaced"}' http://127.0.0.1:4011/v1/mock
```

`--every 0` publishes only when asked, which is what a test wants. Leave
it off and the mock publishes an event of each type every second and a
half, as `evic demo` does.

### 2. See what it can publish

<!-- learn -->
```sh
curl -s http://127.0.0.1:4011/v1/mock | jq -c '.types[]'
```

```json
{"type":"OrderPlaced","data":{"currency":"GBP","orderId":"string","total":0},"valid":true,"errors":[]}
```

The payload is built from the schema: the first of an `enum`, a
`minimum`, a placeholder for a plain string. A message that carries
`examples` in the contract has those used instead, in turn.

### 3. Ask for the event a test needs

`data` is laid over the payload, so you choose only the fields the test
will look for:

<!-- learn -->
```sh
curl -s -d '{"type":"OrderPlaced","data":{"orderId":"o-77"}}' http://127.0.0.1:4011/v1/mock | jq -c .event.data
```

```json
{"currency":"GBP","orderId":"o-77","total":0}
```

It is published to evic like any other event, so everything from the
earlier lessons works on it:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4011/v1/events?type=OrderPlaced&where=data.orderId:o-77' | jq -c '{count, valid: .events[0].valid}'
```

```json
{"count":1,"valid":true}
```

`--to <url>` posts each event to a consumer as well, which is how you
test the service that *handles* `OrderPlaced` before the one that
publishes it exists.

### 4. Give an agent the tools

`evic mcp` is a [Model Context Protocol](https://modelcontextprotocol.io/)
server: it gives an AI agent three tools, `events`, `health` and `mock`,
which ask a running evic over the same HTTP API. An MCP client starts it
for you:

```sh
claude mcp add evic -- evic mcp --url http://127.0.0.1:4011
```

It speaks JSON on its input and output, so you can also see exactly what
an agent sees. This asks the `mock` tool to publish an event, then the
`events` tool to find it:

<!-- learn -->
```sh
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mock","arguments":{"type":"OrderPlaced","data":{"orderId":"o-88"}}}}' \
  '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"events","arguments":{"where":["data.orderId:o-88"],"absent":"2s"}}}' \
  | evic mcp --url http://127.0.0.1:4011 | jq -c 'select(.id == 3) | .result.structuredContent | {count, id: .events[0].id}'
```

```json
{"count":1,"id":"mock-2"}
```

### 5. Brief the agent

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
evic init --agents -C project --url http://127.0.0.1:4011 >/dev/null
ls project/.claude/skills
jq -c .mcpServers.evic project/.mcp.json
```

```
event-design
event-security
evic
{"args":["mcp","--url","http://127.0.0.1:4011"],"command":"evic"}
```

Run it again and nothing is overwritten: a skill you have edited and
the other servers in `.mcp.json` are kept. `evic skill install` and
`evic mcp install` are its two halves, for when you want only one.

### 6. Errors a script can act on

Every command but the full-screen `evic ui` takes `--json`, and every
error carries a stable code, a hint and a link, on stderr:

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

<!-- learn -->
```sh
curl -s -d '{"type":"OrderPlaced","data":{"total":"free"}}' http://127.0.0.1:4011/v1/mock | jq .event.valid
```

```
false
```

The mock publishes what you ask for, even when it breaks the contract,
and says so: that is how you test what a consumer does with a bad
event.

## Exercise

Ask the mock for a type its contract does not have. What does it answer,
and what does the answer tell you?

<details>
<summary>Solution</summary>

```sh
curl -s -d '{"type":"OrderShipped"}' http://127.0.0.1:4011/v1/mock
```

```json
{"error":{"code":"bad-type","param":"type","message":"no contract has a message named \"OrderShipped\": the types are OrderPlaced"}}
```

`400`, with the types it does have. The mock publishes only what a
contract describes, so a test written against it cannot drift from the
contract.

</details>

## Where next

That is the course. From here:

- [The cookbook](../cookbook.md), for recipes
- [For agents and scripts](../agents.md), the contract in full: exit
  codes, `--json` shapes and the schemas
- [The cheat sheet](../cheatsheet.md), evic on one page
