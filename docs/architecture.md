# Architecture

evic does one thing: it hears events and answers questions about them.
This page is the package map, the path an event takes through it, and the
contracts a change is checked against.

## The packages

| Package | Owns | Imports |
| --- | --- | --- |
| `cmd/evic` | `main`: calls `cli.Main` | `cli` |
| `internal/cli` | The commands, flags, exit codes, the error catalogue (`errors.go`) and what is printed; the listen loop `serve` and `tail` share (`listen.go`) | everything below |
| `internal/mcp` | A Model Context Protocol server over stdio or streamable HTTP: `initialize`, `tools/list`, `tools/call`. No SDK | nothing of evic's |
| `skills` | The Agent Skills `evic skill` prints and installs, embedded: `evic`, `event-design` and `event-security` | nothing of evic's |
| `internal/demo` | `evic demo`: a made-up payments service's contract, and the publisher that posts its story to the running evic's own `/v1/ingest` | `contracts` |
| `internal/mock` | `evic mock`: an event for each message of the contracts (`contracts.Example`), posted to the running evic's own `/v1/ingest` and to a consumer, and the `/v1/mock` route that asks for one | `contracts`, `server` |
| `internal/check` | `evic check -C`: its own readers of the requests to evic in a project's `.http` files and of the `.feature` steps that fill them in, and the comparison of what they ask with the contracts | `contracts`, `filter` |
| `internal/ui` | `evic ui`: a model driven by `Update` and drawn by `View`, the program that runs it on a terminal, and the headless driver tests and the screenshot use | `store`, `filter` |
| `internal/server` | The HTTP API: routes, parameters, response and error bodies | `store`, `filter`, `contracts` |
| `internal/safetext` | Text from outside evic (an event's type, a broker's error) made safe to print to a terminal | nothing of evic's |
| `internal/store` | The events held, cursors, queries and absent windows | `envelope`, `filter`, `contracts` |
| `internal/filter` | The `where` syntax: parsing and matching | nothing of evic's |
| `internal/contracts` | AsyncAPI 3 documents, their `$ref`s to other files (`files.go`, confined to the repository), messages that describe a whole CloudEvent (`cloudevent.go`) and payload validation; `Lint`, which reports every problem where `Load` stops at the first, and `Declares`, which says whether a schema has a path | nothing of evic's |
| `internal/envelope` | Reading a message as an event: CloudEvents, EventBridge, a bare message on a subject | `broker` |
| `internal/broker` | `Adapter` and `Message`: the seam a bus sits behind | nothing of evic's |
| `internal/broker/webhook` | The adapter with no bus: events delivered to `POST /v1/ingest` | `broker`, `envelope` |
| `internal/broker/aws` | What the AWS adapters share: settings, Signature Version 4, the JSON and query protocols over signed HTTPS, and the SQS calls | nothing of evic's |
| `internal/broker/eventbridge` | The EventBridge adapter: a temporary rule with an SQS queue as its target | `broker`, `broker/aws` |
| `internal/broker/sns` | The SNS adapter: a temporary SQS queue subscribed to a topic | `broker`, `broker/aws` |
| `internal/broker/kafka` | The Kafka adapter: a reader of topics over its own client for the Kafka protocol, with its own snappy and lz4 decoders; `kafkatest` beneath it is the fake cluster the tests use | `broker` |
| `internal/broker/cloudflare` | The Cloudflare Queues adapter: pulls and acknowledges a queue set up for HTTP pull, over four HTTPS calls; `cloudflaretest` beneath it is the stand-in the tests use | `broker` |
| `internal/broker/rabbitmq` | The RabbitMQ adapter: a queue of its own bound to exchanges, over its own client for AMQP 0-9-1; `rabbitmqtest` beneath it is the fake broker the tests use | `broker` |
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
`serve`, `tail` and `ui` that selects it (`cli/listen.go` constructs the
adapter); its flags in [cli.md](../website/src/content/docs/cli.md); and a line in `CHANGELOG.md`. If the
bus delivers an envelope evic does not read yet, that is a change to
`internal/envelope` and a row in the envelope table of `http-api.md`.

## The adapters, and reconnecting

What each adapter does on the wire (EventBridge, SNS, NATS, Kafka and
RabbitMQ), and how `--reconnect` replaces one that has stopped, are in
[adapters.md](adapters.md).

## The terminal UI

`evic ui` is `listen` (what `serve` runs) with `internal/ui` in front of
it: `watch` in `internal/cli/ui.go` listens on a goroutine, hands each
record to the UI over a channel, and ends each when the other ends, so
the adapter still cleans up and the terminal is restored before any
error is printed.

- **No framework.** The layer is a few hundred lines: `keys.go` decodes
  key presses, `program.go` holds raw mode, the alternate screen and the
  loop, `model.go` is the state and `view.go` draws it. A TUI framework
  would be a dozen modules, and apic's experience is that one can put a
  terminal query with a timeout into every command's start-up.
  `golang.org/x/term` is the one dependency, for raw mode and the
  terminal's size.
- **Update and View.** The model never touches a terminal: `Update`
  takes a key, an event or a size and `View` returns the frame, exactly
  `height` lines of at most `width` columns. Tests drive it through
  `Press`, `Type` and `Resize` in `headless.go`, and `scripts/shot`
  draws `evic-ui.svg` from the same calls, so the picture in the docs
  cannot drift from what the UI draws. `loop` is tested over a pipe.
- **It is the one interactive command**, and the exception to "every
  command works non-interactively": no `--json`, and E109 without a
  terminal. Nothing is only in the UI; `serve` and `tail` show the same
  events.
- Widths are counted in runes, so text in a script whose characters are
  two columns wide will not line up.

## What is planned

Kafka would grow zstd and a
metadata refresh, RabbitMQ would grow streams, NATS would grow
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

Five things are generated, each with a test that fails when the
committed copy is stale: `website/src/content/docs/errors.md` from the catalogue (`task
docs:errors`), the last section of `website/src/content/docs/cli.md` from the command tree
(`task docs:cli`), `website/public/schemas/` from the server's response types (`task
schemas`), the skill's `references/cheatsheet.md` from
`website/src/content/docs/cheatsheet.md` (`task skill`) and
`website/src/content/docs/changelog.md` from `CHANGELOG.md` (`task
docs:changelog`). `task man` writes man pages from the
command tree, for the release archives.

## The agent surface

`evic mcp` (`cli/mcp.go` on `internal/mcp`) serves two read-only tools,
`events` and `health`, and `mock`, which publishes through an `evic
mock`, over stdio or, with `--http`, the streamable HTTP transport
behind `server.Guard` and a bearer token (`cli/mcp_http.go`). `evic mcp
install` and `evic init --agents` write the project's MCP entry that
starts it. All three ask a running evic over the HTTP
API: it is a client of the contract, not a second way in, so it cannot
drift from what `events.http` sees. `skills/` holds the Agent Skills, a directory each: `evic` on asking
evic about events, `event-design` on designing them and
`event-security` on securing them. Each `SKILL.md`
is hand-written; a test checks every command one shows exists, and
another that the binary carries every directory there. A skill's
`evals/evals.json` holds tasks for an agent, each with a command that
says whether it was done; `scripts/agenteval` runs them
([ci.md](ci.md#the-workflows)) and they are not compiled in.
