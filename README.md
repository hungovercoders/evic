<h1 align="center">evic</h1>

<p align="center"><strong>apic calls, evic catches</strong>: evic listens for events and serves what it heard over HTTP, so a test can say "this command caused that event" with the HTTP client it already has.</p>

<div align="center">

[![CI](https://github.com/hungovercoders/evic/actions/workflows/ci.yml/badge.svg)](https://github.com/hungovercoders/evic/actions/workflows/ci.yml) ![Go 1.26+](https://img.shields.io/badge/go-1.26%2B-00ADD8) [![MIT licence](https://img.shields.io/badge/licence-MIT-7c5cff)](LICENSE)

</div>

```sh
evic serve --bus payments --contracts ./asyncapi   # terminal 1: listen on the bus
evic init --apic                       # terminal 2: events.http, in your apic project
apic test                              # features that assert on events
```

```gherkin
Scenario: Settling a payment publishes PaymentSettled
  Given a payment of 25.50 GBP is taken
  When the payment is settled
  Then a PaymentSettled event is published for paymentId "{{paymentId}}"
  And no PaymentFailed event is published for paymentId "{{paymentId}}"
```

[apic](https://apic.sh/) needs no changes for this: evic is an HTTP API,
and `events.http` is a file of ordinary requests against it.

## Install

There is no release yet, so for now:

```sh
go install github.com/hungovercoders/evic/cmd/evic@latest         # Go 1.26+
```

## What it does

- **`evic serve --bus payments`** listens on an Amazon EventBridge bus
  through a temporary rule and queue; with no `--bus`, events are posted
  to `/v1/ingest`. Your tests call the same API either way.
- **`/v1/events`** answers by `type`, by `where=<path>:<value>` on any
  field of the payload, and since a cursor; `absent=3s` asks that nothing
  matching turns up.
- **One shape for every envelope.** CloudEvents and EventBridge events
  both come out with the payload under `data`.
- **Contracts.** `--contracts <dir>` checks each payload against its
  AsyncAPI 3 message and reports `valid` and `errors`.
- **`evic tail`** prints events as JSON lines; **`evic init --apic`**
  writes `events.http`.
- **For agents**: `evic mcp` serves the events as tools, `evic skill
  install` briefs an agent, and every error has a stable code.

## Documentation

[The HTTP API](docs/http-api.md) and [the `where` syntax](docs/where.md)
are the contract: within `/v1` they only grow. Then
[the commands](docs/cli.md), [validation](docs/validation.md) and
[examples/payments](examples/payments), the whole idea in one directory
(`task test:integration` runs it).

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) first, [AGENTS.md](AGENTS.md) if you
are an AI agent, and [docs/README.md](docs/README.md) for the routing table.
Report a security problem privately ([SECURITY.md](SECURITY.md)).
