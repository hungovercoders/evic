<h1 align="center">evic</h1>

<p align="center"><strong>apic calls, evic catches</strong>: evic listens for events and serves what it heard over HTTP, so a test can say "this command caused that event" with the HTTP client it already has.</p>

<div align="center">

[![CI](https://github.com/hungovercoders/evic/actions/workflows/ci.yml/badge.svg)](https://github.com/hungovercoders/evic/actions/workflows/ci.yml) ![Go 1.26+](https://img.shields.io/badge/go-1.26%2B-00ADD8) [![MIT licence](https://img.shields.io/badge/licence-MIT-7c5cff)](LICENSE)

</div>

```sh
evic serve --contracts ./asyncapi      # terminal 1: listen on 127.0.0.1:4010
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

[apic](https://apic.sh/) needs no changes and no plugin for this: evic is an
HTTP API, and `events.http` is a file of ordinary requests against it.
Anything that speaks HTTP can ask the same questions.

```sh
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1'
```

```json
{
  "count": 1,
  "cursor": "kz3f8a1c2b.7",
  "events": [
    {
      "id": "e-1",
      "type": "PaymentSettled",
      "source": "payments-api",
      "time": "2026-12-07T10:00:00Z",
      "data": { "paymentId": "p-1", "amount": 10.5 },
      "valid": true,
      "errors": []
    }
  ]
}
```

## Install

There is no release yet. Until there is one:

```sh
go install github.com/hungovercoders/evic/cmd/evic@latest         # Go 1.26+
```

`install.sh` and `install.ps1` install a release binary once one is
published.

## What it does

- **`evic serve`** keeps the events it hears in memory and answers
  questions about them at `/v1/events`: by `type`, by
  `where=<path>:<value>` on any field of the payload, and since a cursor.
  `absent=3s` asks the opposite question, that nothing matching turns up.
- **One shape for every envelope.** CloudEvents and raw EventBridge events
  both come out with the payload under `data`, so `where=data.paymentId:p-1`
  works whichever you publish.
- **Contracts.** With `--contracts <dir>` each payload is checked against
  the AsyncAPI 3 message named after its type, and the verdict is in the
  response as `valid` and `errors`.
- **`evic tail`** prints events as JSON lines as they arrive, for watching
  and for `jq`.
- **`evic init --apic`** writes `events.http` into an apic project, with
  the step phrases above.

The full API, the `where` syntax and every error are in
[docs/http-api.md](docs/http-api.md). It is a contract: within `/v1` it
only grows.

## Where events come from

Today, from HTTP. Whatever publishes your events posts them to
`POST /v1/ingest`, as CloudEvents or EventBridge events, one or a batch:
the service under test pointed at evic instead of its bus, an EventBridge
API destination, or an SNS HTTP subscription.

Listening on a bus directly is next: `evic serve --bus <name>` for
EventBridge, with a temporary rule and queue that evic removes when it
stops. Buses sit behind one small interface
([docs/architecture.md](docs/architecture.md)), so SNS and Kafka can
follow. None of that changes the API your tests call.

## The example

[examples/payments](examples/payments) is the whole idea in one directory:
a small API that publishes `PaymentSettled`, its AsyncAPI contract,
`payments.http` and `events.http`, and a feature that ties them together.

```sh
task test:integration     # builds both, starts both, runs apic test against them
```

## Commands

| Command | Does |
| --- | --- |
| `evic serve [--addr 127.0.0.1:4010] [--contracts dir] [--buffer 1000] [--quiet]` | Listen, and serve the HTTP API until interrupted |
| `evic tail [--addr 127.0.0.1:4010] [--contracts dir]` | Listen, and print each event as a line of JSON |
| `evic init --apic [-C dir] [--url http://127.0.0.1:4010] [--force]` | Write `events.http` into an apic project |
| `evic version` | Print the version |

Every command takes `--json`. Exit codes: `0` ok, `1` evic could not do
what was asked, `2` usage.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) first, [AGENTS.md](AGENTS.md) if you
are an AI agent, and [docs/README.md](docs/README.md) for the routing table.
Report a security problem privately ([SECURITY.md](SECURITY.md)).
