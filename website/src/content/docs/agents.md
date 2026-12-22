---
title: For agents and scripts
description: "What a program can rely on when it drives evic: exit codes, what --json prints for each command, error codes, the MCP tools and the Agent Skill."
---

evic is built to be driven by a program as readily as by a person: a
shell script, a CI job, an AI agent. This page is what such a caller can
rely on. Like [the HTTP API](http-api.md), it is a contract: within a
major version a change here may only add.

## The rules

- **No prompts.** Every command runs to the end, or until interrupted,
  without asking anything. [`evic ui`](cli.md#evic-ui) and `evic demo
  --ui` are the exception: they draw on a terminal, and without one they
  exit `2` with [E109](errors.md#e109) and do nothing else.
- **Exit codes mean one thing each.**

  | Exit | Means |
  | --- | --- |
  | `0` | evic did what was asked. For `serve`, `tail`, `demo` and `mock` that includes being stopped with Ctrl-C or `SIGTERM` |
  | `1` | The command was well formed and evic could not do it: a bus that refused, a connection that ended, a file that cannot be written |
  | `2` | The command line was wrong: an unknown flag, an address that is not one, flags that do not go together |

- **stdout is the answer, stderr is the commentary.** `serve` writes
  nothing to stdout at all; `tail` writes only events.
- **`--json` works on every command bar `evic ui`**, and makes everything a program
  might read JSON, errors included.
- **A question's answer is in the HTTP response, not in an exit code.**
  "Was the event published?" is asked of `/v1/events`; `count` says. An
  evic command exiting `0` says only that evic ran.

## What `--json` prints

| Command | stdout | stderr |
| --- | --- | --- |
| `evic serve --json` | nothing | First `{"listening": "http://…", "adapter": "…", "contracts": […]}`, written only once events will be caught; then one event per line, in the shape `/v1/events` returns them. `--quiet` drops the events. With `--reconnect`, `{"reconnecting": true, "adapter": "…", "reason": "…"}` when the connection to the bus ends and `{"reconnected": true, "adapter": "…", "away": "1.2s", "missed": true}` when evic is listening again; `missed` is `false` on Kafka, which reads on from where it stopped |
| `evic demo --json` | nothing | The same as `serve --json` |
| `evic mock --json` | nothing | The same as `serve --json`, and `{"mock": "invalid", "types": […]}` when a payload it built breaks its own contract, `{"mock": "undelivered", "reason": "…"}` when an event could not be delivered |
| `evic tail` | One event per line, with or without `--json` | A line saying what it is tailing |
| `evic check --json` | `{"ok": false, "errors": 1, "warnings": 0, "documents": 1, "messages": ["…"], "requests": 5, "steps": 11, "findings": [{"file": "…", "line": 24, "severity": "error", "rule": "bad-example", "message": "…"}]}`; `requests` and `steps` only with `-C`. `ok` is what the exit code says | nothing when `ok`; otherwise the [E206](errors.md#e206) error object |
| `evic check --format github` | One `::error file=…,line=…,title=…::message` or `::warning …` line per finding, then the summary line of the text report | The error as text when not `ok` |
| `evic check --format sarif` | A SARIF 2.1.0 log: `runs[0].results`, each with `ruleId`, `level`, `message.text` and a location, and `runs[0].tool.driver.rules` | The error as text when not `ok` |
| `evic init --apic --json` | `{"written": ["…/events.http"], "skipped": []}` | nothing |
| `evic init --agents --json` | `{"written": ["…"], "skipped": ["…"]}`: the files written, and the installed skills and unchanged `.mcp.json` it kept | nothing |
| `evic skill [name] --json` | `{"name": "evic", "files": {"SKILL.md": "…", "references/cheatsheet.md": "…"}, "skills": ["evic", "event-design", "event-security"]}`: the files of the skill named (`evic` when none is), and every skill evic carries | nothing |
| `evic skill install [name] --json` | `{"name": "evic", "skills": ["evic", "event-design", "event-security"], "written": ["…"]}`: `skills` is what was installed, every skill or the one named | nothing |
| `evic version --json` | `{"version": "…"}` | nothing |
| `evic mcp` | The protocol, which is JSON already | nothing |
| `evic mcp --http … --json` | `{"listening": "http://…/mcp", "auth": "none"}` once it is listening; `auth` is `bearer` when a token is wanted. The protocol itself is on that address | nothing |
| `evic mcp install --json` | `{"written": ["…/.mcp.json"], "unchanged": []}` | nothing |

`adapter` is `webhook`, `eventbridge`, `sns`, `nats`, `kafka`, `rabbitmq` or `cloudflare`.
`contracts` is the event types that will be validated, and `null`
without `--contracts`.

## Errors

A failed command writes one object to stderr with `--json`, and exits
with its `exit`:

```json
{"error": "unknown flag: --nope", "exit": 2, "code": "E101", "hint": "Check the command's flags with evic <command> --help.", "docs": "https://evic.sh/errors/#e101"}
```

Branch on `code`. It never changes meaning and new ones are only added;
`error` and `hint` are for a person and may be reworded. Codes starting
`E1` are the command line and exit `2`; codes starting `E2` are evic
failing to do what a well-formed command asked and exit `1`.
[The errors page](errors.md) has every one.

The HTTP API has its own errors, such as `bad-where`: they are answers
to a request, come back with status `400` when the request is wrong
(`404`, `405`, `413` and `503` for the rest) and are listed with
[the API](http-api.md#errors).

## Starting evic from a script

```sh
evic serve --addr 127.0.0.1:0 --contracts ./asyncapi --json 2> evic.log &
pid=$!
until url=$(jq -er 'select(.listening) | .listening' evic.log 2>/dev/null | head -1); do sleep 0.2; done

# ... run what publishes, and ask "$url/v1/events" ...

kill "$pid"; wait "$pid"     # SIGTERM: evic cleans up and exits 0
```

- Port `0` picks a free port, and the `listening` line says which.
- That line is written only when evic is ready, so reading it is the
  wait. On a fixed address, `GET /v1/health` answering `200` says the
  same.
- Stop it with `SIGTERM` or Ctrl-C, never `SIGKILL`: with `--bus` evic
  has a rule and a queue on the bus to remove.

Then ask the way [the skill](#the-agent-skills) describes: take a
`cursor`, do the thing, and ask with `since`.

## MCP

```sh
evic mcp [--url http://127.0.0.1:4010]
evic mcp install                   # register it in this project's .mcp.json
```

For an agent that calls tools rather than running commands, `evic mcp`
is a [Model Context Protocol](https://modelcontextprotocol.io/) server
on stdin and stdout with two read-only tools, `events` and `health`,
which ask a running `evic serve`, and `mock`, which lists what an `evic
mock` can publish and has it publish one. A request evic refuses comes back as a
tool error carrying evic's own error body, so the agent can correct it
and call again. [The commands](cli.md#evic-mcp) has the tools' arguments.
`evic mcp install` adds the server to `.mcp.json`, where Claude Code and
other clients find it, and keeps the other servers there.

For an agent that is not on this machine, `evic mcp --http host:port`
serves the same tools over HTTP at `/mcp`. Off a loopback address it
must be given a bearer token, in `--token` or `EVIC_MCP_TOKEN`;
[the commands](cli.md#over-http) has the rest.

A client that installs servers from a catalogue finds evic in the
[MCP registry](https://registry.modelcontextprotocol.io/) as
`io.github.hungovercoders/evic`: the `ghcr.io/hungovercoders/evic`
image running `evic mcp --url http://host.docker.internal:4010`, which
asks the `evic serve` on the machine Docker runs on.

## The Agent Skills

```sh
evic init --agents                 # the skills and the MCP server, in one command
evic skill install                 # all of them, into .claude/skills and .agents/skills
evic skill install event-design    # or one of them
```

evic carries three [Agent Skills](https://agentskills.io/), compiled into
the binary so they match the evic that printed them:

| Skill | Briefs an agent on |
| --- | --- |
| `evic` | Asking evic about events: the mark, act, ask loop, what `count` of `0` means straight after an action, why `valid: null` is not a pass, and how to get events to evic |
| `event-design` | Designing the events themselves: names and types, thin and full payloads, the envelope, duplicates and order, breaking changes, and the AsyncAPI document, each with the `evic check`, `evic mock` or question that proves it |
| `event-security` | Securing them: what must never be in a payload and how the contract refuses it, who may publish and subscribe, signed webhooks, replays and duplicates as attacks, poison messages and dead-letter queues, and keeping a test tool such as evic away from production |

`evic skill` prints the first and `evic skill <name>` the others.
Each has tasks an agent is set with and without it, to measure what the
briefing changes; they are in
[`skills/`](https://github.com/hungovercoders/evic/tree/main/skills)
beside the skill.

## JSON Schemas

The shapes are published as JSON Schemas at `https://evic.sh/schemas/`,
one file each, such as
[`events.schema.json`](https://evic.sh/schemas/events.schema.json)
(their source is
[`website/public/schemas/`](https://github.com/hungovercoders/evic/tree/main/website/public/schemas)):
the answer of `/v1/events`, one event, the search body, the health
answer, the API's error, the `--json` error object, and the body and
the two answers of `/v1/mock`. They are
generated from the types evic serialises, and a test fails when they
drift.

## Reading these docs as an agent

Every page here is also served as plain text, generated from the pages
themselves, so an agent can read the documentation without parsing HTML:

- [`llms.txt`](https://evic.sh/llms.txt) lists
  every page with a one-line summary, in reading order. Fetch it first
  and follow only the links the task needs.
- [`llms-full.txt`](https://evic.sh/llms-full.txt)
  is every page in one Markdown document, for an agent that would
  rather load the whole manual once.
- Every page is served as Markdown at its own address with `.md` on the
  end:
  [`cli.md`](https://evic.sh/cli.md) for
  [the commands](cli.md), and `index.md` for the landing page. The links
  in `llms.txt` go to these, and each page names its own in a
  `<link rel="alternate" type="text/markdown">` and in a `Link`
  response header, so it can be found without parsing the page.

Inside a project, `evic skill` prints the same briefing the Agent Skill
installs, and `evic <command> --help` is always right for the binary on
the machine, whichever version of the docs the agent read. `evic
version --json` names that binary's release, and the
[changelog](changelog.md) says what each release added or changed, so
an agent can tell whether a command the docs describe is in the binary
it has.
