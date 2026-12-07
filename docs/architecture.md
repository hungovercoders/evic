# Architecture

evic does one thing: it hears events and answers questions about them.
This page is the package map, the path an event takes through it, and the
contracts a change is checked against.

## The packages

| Package | Owns | Imports |
| --- | --- | --- |
| `cmd/evic` | `main`: calls `cli.Main` | `cli` |
| `internal/cli` | The commands, flags, exit codes and what is printed; the listen loop `serve` and `tail` share (`listen.go`) | everything below |
| `internal/server` | The HTTP API: routes, parameters, response and error bodies | `store`, `filter`, `contracts` |
| `internal/store` | The events held, cursors, queries and absent windows | `envelope`, `filter`, `contracts` |
| `internal/filter` | The `where` syntax: parsing and matching | nothing of evic's |
| `internal/contracts` | AsyncAPI 3 documents and payload validation | nothing of evic's |
| `internal/envelope` | Reading a message as an event: CloudEvents, EventBridge | `broker` |
| `internal/broker` | `Adapter` and `Message`: the seam a bus sits behind | nothing of evic's |
| `internal/broker/webhook` | The adapter with no bus: events delivered to `POST /v1/ingest` | `broker`, `envelope` |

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
adapter); its flags in [cli.md](cli.md); and a line in `CHANGELOG.md`. If the
bus delivers an envelope evic does not read yet, that is a change to
`internal/envelope` and a row in the envelope table of `http-api.md`.

## What is planned

The first pass ships the webhook adapter only. The second is EventBridge:
`evic serve --bus <name> [--pattern file]` creates a temporary rule and
SQS queue in `Open`, long-polls the queue in `Receive` and removes both
in `Close`, working against any emulator through `AWS_ENDPOINT_URL`;
`evic tail <bus>` follows. SNS and Kafka adapters would sit beside it.
None of that changes the HTTP API.

## The contracts

Three things are public and are changed only deliberately:

1. **The HTTP API under `/v1`**, the `where` syntax included.
   [http-api.md](http-api.md) states it and
   `internal/server/contract_test.go` pins it. Within `/v1`, add only.
2. **Exit codes**: `0` ok; `1` evic could not do what was asked (an
   adapter failed, a file could not be written); `2` usage (a bad flag, a
   contracts directory with nothing in it, an address that cannot be
   bound). `serve` and `tail` exit `0` when interrupted.
3. **`--json` output**: `version` and `init` print one JSON document on
   stdout; an error is `{"error", "exit"}` on stderr; `serve --json` logs
   one JSON object per line on stderr, the first being `{"listening",
   "adapter", "contracts"}`, which `scripts/integration` reads to find the
   port. `tail` prints events as JSON lines on stdout with or without it.

## Adding a command

One file in `internal/cli`, added to the root in `root.go`; it must work
with no terminal and honour `--json`; a usage mistake returns
`usagef(...)` so it exits `2`; a test in `cli_test.go` that runs it
through `App.Run`; a section in [cli.md](cli.md) and a line in `CHANGELOG.md`.
