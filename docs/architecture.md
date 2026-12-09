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
| `internal/demo` | `evic demo`: a made-up payments service's contract, and the publisher that posts its story to the running evic's own `/v1/ingest` | `contracts` |
| `internal/ui` | `evic ui`: a model driven by `Update` and drawn by `View`, the program that runs it on a terminal, and the headless driver tests and the screenshot use | `store`, `filter` |
| `internal/server` | The HTTP API: routes, parameters, response and error bodies | `store`, `filter`, `contracts` |
| `internal/store` | The events held, cursors, queries and absent windows | `envelope`, `filter`, `contracts` |
| `internal/filter` | The `where` syntax: parsing and matching | nothing of evic's |
| `internal/contracts` | AsyncAPI 3 documents and payload validation | nothing of evic's |
| `internal/envelope` | Reading a message as an event: CloudEvents, EventBridge, a bare message on a subject | `broker` |
| `internal/broker` | `Adapter` and `Message`: the seam a bus sits behind | nothing of evic's |
| `internal/broker/webhook` | The adapter with no bus: events delivered to `POST /v1/ingest` | `broker`, `envelope` |
| `internal/broker/eventbridge` | The EventBridge adapter: a temporary rule and SQS queue, and the signed HTTPS client that makes them | `broker` |
| `internal/broker/kafka` | The Kafka adapter: a reader of topics over its own client for the Kafka protocol, with its own snappy and lz4 decoders; `kafkatest` beneath it is the fake cluster the tests use | `broker` |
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

## The Kafka adapter

`evic serve --kafka <brokers> --topic <topic>` and the same on
`evic tail` select it;
[cli.md](../website/src/content/docs/cli.md#listening-on-kafka) has what
a user sees.

- **No client library.** `wire.go` is the framing and the types;
  `kafka.go` makes five requests, each pinned in `versions` at the oldest
  version that carries what evic needs and that a 4.x broker still
  takes: ApiVersions 0, Metadata 4, ListOffsets 1, Fetch 4, and
  SaslHandshake 1 with SaslAuthenticate 0. None is a flexible version,
  so there are no tagged fields to read. Raising one means reading its
  schema in Kafka's protocol guide again, field by field.
- **No consumer group.** evic is a spy, not a consumer: it must see
  every message and must not take one from the service's own
  consumers, so it reads partitions directly and commits nothing.
- **Open** asks the first seed broker that answers for the topics'
  metadata, connects to each partition leader at the address it
  advertises, asks each for where its partitions end (ListOffsets with
  -1) and starts one goroutine per leader. A message produced after
  Open returns has an offset at or past those, so it is caught.
- **Receive** hands over what the readers have queued. Each reader
  long-polls its broker with one Fetch for all its partitions. Any
  error is fatal, a moved leader included: there is no metadata refresh
  and no reconnect, for the reason NATS has none.
- **Records** (`records.go`) are the 0.11 batch format. A batch is
  returned whole even when it starts before the offset asked for, so
  records below the partition's offset are dropped; control batches are
  passed over; a batch cut short by the fetch's size is left for the
  next one. gzip is the standard library's; `snappy.go` and `lz4.go`
  are decoders written from the formats' descriptions, snappy in both
  the bare block and the framing Kafka's Java client wraps it in. zstd
  would need a decoder of its own and is refused by name.
- **SASL** (`sasl.go`) is PLAIN and SCRAM from RFC 5802, which checks
  the broker's proof as well as giving evic's.
- The adapter sets `broker.AttrSubject` to the topic on every message,
  after the headers, and `envelope.Read` reads `ce_` headers as it does
  `ce-`: Kafka's binding of CloudEvents spells them that way.
- It has been run against Apache Kafka 4.1 by hand (every compression,
  PLAIN and both SCRAMs, TLS); CI runs it against `kafkatest` only.

## The RabbitMQ adapter

`evic serve --rabbitmq <url> --exchange <exchange>` and the same on
`evic tail` select it;
[cli.md](../website/src/content/docs/cli.md#listening-on-rabbitmq) has
what a user sees.

- **Its own client.** `wire.go` is AMQP 0-9-1's framing, the methods
  evic sends and reads, and field tables; `rabbitmq.go` logs in with
  `PLAIN`, opens one channel, then declares, binds and consumes.
- **A queue of its own**, declared with no name, exclusive and
  auto-delete, and consumed without acknowledgements. Reading a queue a
  service owns would take its messages, so there is no flag for it.
  `Close` says `connection.close` and hangs up; the broker deletes the
  queue with the connection.
- **Open returns once `basic.consume-ok` arrives**, after every bind.
  The broker says no by closing the channel or connection with a reason,
  and that text is the error; the `authentication_failure_close`
  capability makes it say why a login failed, not just hang up.
- **Heartbeats** at the broker's interval, capped at thirty seconds;
  two intervals of silence is a dead connection.
- **No reconnect.** The connection ending, the broker closing it and
  `basic.cancel` (the queue was deleted) are all E203.
- Headers are copied as text (a nested table or array is left out), and
  `broker.AttrSubject` is the routing key, or the exchange when there is
  none. `envelope.Read` reads `cloudevents:` and `cloudevents_` headers
  as it does `ce-`: the AMQP binding of CloudEvents spells them so.
- It has been run against RabbitMQ 3.12 by hand (every exchange type, a
  virtual host, TLS, a body in several frames, an idle connection); CI
  runs it against `rabbitmqtest` only.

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

An SNS adapter would sit beside these, Kafka would grow zstd and a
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
