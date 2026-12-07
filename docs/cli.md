# Commands

What each evic command does, its flags and what it prints. Every command
takes `--json` and works with no terminal. Exit codes: `0` ok, `1` evic
could not do what was asked, `2` usage. `evic <command> --help` has the
same ground.

## `evic serve`

```sh
evic serve [--addr 127.0.0.1:4010] [--contracts dir] [--buffer 1000] [--quiet]
```

Listens for events and serves the [HTTP API](http-api.md) until
interrupted, then cleans up and exits `0`.

| Flag | Default | Means |
| --- | --- | --- |
| `--addr` | `127.0.0.1:4010` | Where to listen. Port `0` picks a free one; the first line on stderr says which |
| `--contracts` | none | A directory of AsyncAPI 3 documents to [validate payloads](validation.md) against |
| `--buffer` | `1000` | How many events to keep; the oldest are dropped first |
| `--quiet` | off | Do not log each event |

stdout stays empty. stderr gets a line saying where evic is listening,
then one line per event: its time, type and id, and `valid` or `INVALID`
with the reason when a contract covers it. With `--json` each of those is
a JSON object instead, the first being
`{"listening": "http://127.0.0.1:4010", "adapter": "webhook", "contracts": [...]}`.

Events reach it at `POST /v1/ingest`: see
[Ingest](http-api.md#ingest).

## `evic tail`

```sh
evic tail [--addr 127.0.0.1:4010] [--contracts dir]
evic tail | jq 'select(.valid == false)'
```

Listens as `serve` does and writes each event to stdout as one line of
JSON, in the shape `/v1/events` returns them. Nothing is kept: there is
`/v1/ingest` and `/v1/health`, and no `/v1/events`. It runs until
interrupted.

## `evic init --apic`

```sh
evic init --apic [-C dir] [--url http://127.0.0.1:4010] [--force]
```

Writes `events.http` into an apic project: requests against evic, each
with a step phrase.

| Phrase | Does |
| --- | --- |
| `I am watching for events` | Captures a cursor; later phrases see only events heard after it |
| `a {type} event is published for {field} {value}` | Polls (`# @retry 20 250ms`) until an event of that type has `data.<field>` equal to the value; fails if its payload broke its contract |
| `no {type} event is published for {field} {value}` | Watches for three seconds and fails if one turns up |
| `I list the events` | Everything heard since watching began |

`{field}` is a path beneath `data`, so `customer.id` works. The file is
yours afterwards: add phrases in your own words beside these, and change
the window or the retry to suit. `--url` sets the file's `evicUrl`, which
an environment in `http-client.env.json` can override. An existing
`events.http` is left alone unless `--force` is given.

## `evic version`

Prints `evic <version>`, or `{"version": "..."}` with `--json`.
