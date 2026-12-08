# Architecture

evic does one thing: it hears events and answers questions about them.
This page is the package map, the path an event takes through it, and the
contracts a change is checked against.

## The packages

| Package | Owns | Imports |
| --- | --- | --- |
| `cmd/evic` | `main`: calls `cli.Main` | `cli` |
| `internal/cli` | The commands, flags, exit codes, the error catalogue (`errors.go`) and what is printed; the listen loop `serve` and `tail` share (`listen.go`) | everything below |
| `internal/mcp` | A Model Context Protocol server over stdio: `initialize`, `tools/list`, `tools/call`. No SDK | nothing of evic's |
| `skills` | The Agent Skill `evic skill` prints and installs, embedded | nothing of evic's |
| `internal/server` | The HTTP API: routes, parameters, response and error bodies | `store`, `filter`, `contracts` |
| `internal/store` | The events held, cursors, queries and absent windows | `envelope`, `filter`, `contracts` |
| `internal/filter` | The `where` syntax: parsing and matching | nothing of evic's |
| `internal/contracts` | AsyncAPI 3 documents and payload validation | nothing of evic's |
| `internal/envelope` | Reading a message as an event: CloudEvents, EventBridge, a bare message on a subject | `broker` |
| `internal/broker` | `Adapter` and `Message`: the seam a bus sits behind | nothing of evic's |
| `internal/broker/webhook` | The adapter with no bus: events delivered to `POST /v1/ingest` | `broker`, `envelope` |
| `internal/broker/eventbridge` | The EventBridge adapter: a temporary rule and SQS queue, and the signed HTTPS client that makes them | `broker` |
| `internal/broker/nats` | The NATS adapter: a subscriber over its own client for the NATS protocol; `natstest` beneath it is the fake server the tests use | `broker` |

Nothing imports apic. `scripts/integration` runs apic as a program, and
`examples/payments` is a project apic reads; that is the whole of the
relationship.

## An event's path

```text
bus ──▶ broker.Adapter.Receive ──▶ envelope.Read ──▶ contracts.Validate ──▶ store.Add
                                                                               │
                         GET /v1/events ──▶ server ──▶ filter.Parse ──▶ store.Find / store.Absent
```

1. An adapter hands over `broker.Message`s: bytes, the bus's headers and
   when they arrived. It does not look inside.
2. `envelope.Read` works out what the bytes are and returns an `Event`
   with the payload under `Data`, whatever the envelope called it. A
   message it cannot read is logged and skipped; one bad event must not
   end a test run.
3. `contracts.Set.Validate` checks the payload against the message named
   after the event's type, if `--contracts` was given and one is.
4. `store.Add` gives the event a sequence number (and an id if it had
   none), keeps it, drops the oldest beyond `--buffer` and wakes any
   absent window that is watching.
5. A query parses its `where` conditions once, then `store.Find` walks
   the held events. `store.Absent` does the same and, finding nothing,
   sleeps until the next `Add` or the end of its window.

## The adapter interface

```go
type Adapter interface {
    Name() string
    Open(ctx context.Context) error
    Receive(ctx context.Context) ([]Message, error)
    Close(ctx context.Context) error
}
```

- `Open` creates whatever the adapter needs, temporary resources
  included, and returns only once events published from then on will be
  caught. `/v1/health` answers `503` until it has.
- `Receive` blocks until there are messages or the context ends.
- `Close` removes everything `Open` created. It is idempotent and takes a
  context of its own, because the run's context is already cancelled when
  Ctrl-C arrives. `cli.listen` defers it, so it runs on every way out.

An adapter does not parse events. That keeps one reading of CloudEvents
and EventBridge for every bus, and keeps a broker's SDK inside its own
package: nothing outside `internal/broker/<name>` may import one.

To add an adapter: a package under `internal/broker` implementing the
interface, with a test that asserts `var _ broker.Adapter`; a flag on
`serve` and `tail` that selects it (`cli/listen.go` constructs the
adapter); its flags in [cli.md](../website/src/content/docs/cli.md); and a line in `CHANGELOG.md`. If the
bus delivers an envelope evic does not read yet, that is a change to
`internal/envelope` and a row in the envelope table of `http-api.md`.

## The EventBridge adapter

`evic serve --bus <name>` and `evic tail <bus>` select it
(`cli/listen.go`); [cli.md](../website/src/content/docs/cli.md#listening-on-a-bus) has what a user
sees, the settings it reads and the permissions it needs.

- **No SDK.** `client.go` speaks the two services' JSON protocols and
  `sigv4.go` signs, both written from AWS's documentation; `config.go`
  resolves the standard `AWS_*` names and the shared files. The adapter
  itself is written against the `api` interface in `client.go`, which is
  also what its tests fake.
- **Open** is `PutRule`, `CreateQueue` (with the policy that lets the
  rule send to it), `GetQueueAttributes`, `PutTargets`, then the probe.
  A rule is not live the moment AWS accepts it, so Open publishes a probe
  event to the bus and looks for it in the queue, each second, until one
  arrives. A caller's `--pattern` is wrapped as `{"$or": [pattern,
  probe]}` so the probe travels the same rule and target real events do.
- **Receive** long-polls for twenty seconds, deletes what it took, and
  drops probes: the one time an adapter looks at a body, and only for
  this run's random token. A failed poll is retried; three in a row end
  the run.
- **Close** removes the target, the rule and the queue, each whatever
  became of the one before, counting "not there" as removed. Open records
  a thing before the call that creates it, so a call whose answer was
  lost is still cleaned up, and runs Close itself when it fails.
- Names are `evic-<8 hex>`, new each run: SQS refuses a queue name for a
  minute after one is deleted.

## The NATS adapter

`evic serve --nats <url>` and `evic tail --nats <url>` select it;
[cli.md](../website/src/content/docs/cli.md#listening-on-nats) has what a
user sees.

- **No client library.** `nats.go` speaks the text protocol from NATS's
  documentation: `INFO`, `CONNECT`, `SUB`, `PING`/`PONG`, `MSG`, `HMSG`
  and `-ERR`. Core NATS only: no JetStream, no NKey or JWT signing.
- **Open** dials, reads `INFO`, upgrades to TLS when the address or the
  server asks, then sends `CONNECT`, a `SUB` per subject and a `PING` in
  one write. The server answers in order, so the `PONG` is the proof the
  subscriptions are in place. Any `-ERR` before it, a refused login or
  subscription, fails Open.
- **Receive** hands over what a reader goroutine has queued, up to a
  hundred at a time. The connection ending is fatal and there is no
  reconnect: a test must not pass because evic missed the event.
- **Close** closes the connection. Nothing was created, so nothing is
  left behind.
- The adapter sets `broker.AttrSubject` on every message, after the
  headers so none can forge it. That is how `envelope.Read` names a
  message with no envelope: its type is its subject.

## What is planned

SNS and Kafka adapters would sit beside these, NATS would grow
JetStream and `.creds` authentication if they are asked for, and the EventBridge
client would grow the rest of AWS's credential chain if static keys
prove too little. None of that changes the HTTP API.

## The contracts

Three things are public and are changed only deliberately:

1. **The HTTP API under `/v1`**, the `where` syntax included.
   [http-api.md](../website/src/content/docs/http-api.md) states it and
   `internal/server/contract_test.go` pins it. Within `/v1`, add only.
2. **Exit codes**: `0` ok; `1` evic could not do what was asked (an
   adapter failed, a file could not be written); `2` usage (a bad flag, a
   contracts directory with nothing in it, an address that cannot be
   bound). `serve` and `tail` exit `0` when interrupted.
3. **`--json` output**: `version`, `init` and `skill` print one JSON
   document on stdout; an error is `{"error", "exit", "code", "hint",
   "docs"}` on stderr, `code` being its entry in the catalogue
   ([errors.md](../website/src/content/docs/errors.md)); `serve --json` logs
   one JSON object per line on stderr, the first being `{"listening",
   "adapter", "contracts"}`, which `scripts/integration` reads to find the
   port; it is written only once events will be caught. `tail` prints events as JSON lines on stdout with or without it.

## Adding a command

One file in `internal/cli`, added to the root in `root.go`; it must work
with no terminal and honour `--json`; a usage mistake returns
`usagef(CodeX, ...)` so it exits `2`, and a failure `failf(CodeX, ...)`;
a test that runs it through `App.Run`; a section in [cli.md](../website/src/content/docs/cli.md),
`task docs:cli`, a line in [cheatsheet.md](../website/src/content/docs/cheatsheet.md) and one in
`CHANGELOG.md`.

## Errors and generated files

Every error a command returns carries a code from `Catalogue` in
`internal/cli/errors.go`: E1xx is the command line (exit 2), E2xx a
failure (exit 1). A new code needs its entry there and a case in
`errors_test.go`, which runs a real command for every code. A code never
changes meaning.

Four things are generated, each with a test that fails when the
committed copy is stale: `website/src/content/docs/errors.md` from the catalogue (`task
docs:errors`), the last section of `website/src/content/docs/cli.md` from the command tree
(`task docs:cli`), `schemas/` from the server's response types (`task
schemas`) and the skill's `references/cheatsheet.md` from
`website/src/content/docs/cheatsheet.md` (`task skill`). `task man` writes man pages from the
command tree, for the release archives.

## The agent surface

`evic mcp` (`cli/mcp.go` on `internal/mcp`) serves two read-only tools,
`events` and `health`, that ask a running `evic serve` over the HTTP
API: it is a client of the contract, not a second way in, so it cannot
drift from what `events.http` sees. `skills/evic` is the Agent Skill;
`SKILL.md` is hand-written and a test checks every command it shows
exists.
