<p align="center"><img src="website/src/assets/logo.svg" width="72" alt=""></p>
<h1 align="center">evic</h1>

<p align="center"><strong>apic calls, evic catches</strong>: evic listens for events and serves what it heard over HTTP, so a test can say "this command caused that event" with the HTTP client it already has.</p>

<div align="center">

[![CI](https://github.com/hungovercoders/evic/actions/workflows/ci.yml/badge.svg)](https://github.com/hungovercoders/evic/actions/workflows/ci.yml) ![Go 1.26+](https://img.shields.io/badge/go-1.26%2B-00ADD8) [![MIT licence](https://img.shields.io/badge/licence-MIT-7c5cff)](LICENSE)

</div>

<p align="center"><picture><source media="(prefers-reduced-motion: reduce)" srcset="website/public/assets/evic-demo-poster.svg"><img src="website/public/assets/evic-demo.svg" width="820" alt="evic serve"></picture></p>

After `evic init --apic`, an `apic test` feature asks the same:

```gherkin
Scenario: Settling a payment publishes PaymentSettled
  Given a payment of 25.50 GBP is taken
  When the payment is settled
  Then a PaymentSettled event is published for paymentId "{{paymentId}}"
  And no PaymentFailed event is published for paymentId "{{paymentId}}"
```

[apic](https://apic.sh/) needs no changes: `events.http` is a file of
ordinary requests against evic's HTTP API.

## Install

There is no release yet, so for now:

```sh
go install github.com/hungovercoders/evic/cmd/evic@latest         # Go 1.26+
```

## What it does

- **`evic serve --bus payments`** listens on an Amazon EventBridge bus
  through a temporary rule and queue, `--nats <url>` on NATS subjects;
  with neither, events are posted to `/v1/ingest`. Your tests call the same API either way.
- **`/v1/events`** answers by `type`, by `where=<path>:<value>` and since
  a cursor; `absent=3s` asks that nothing matching turns up.
- **One shape.** CloudEvents and EventBridge events both come out with
  the payload under `data`.
- **Contracts.** `--contracts <dir>` checks each payload against its
  AsyncAPI 3 message.
- **`evic tail`** prints events as JSON lines.
- **For agents**: `evic mcp`, `evic skill install`, a code on every error.

## Documentation

[hungovercoders.github.io/evic](https://hungovercoders.github.io/evic/)
has getting started, the commands, and the HTTP API and `where` syntax,
which are the contract and only grow within `/v1`.
[examples/payments](examples/payments) is the whole idea in one
directory.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) first, [AGENTS.md](AGENTS.md) if you
are an AI agent, and [docs/README.md](docs/README.md) for the routing table.
Report a security problem privately ([SECURITY.md](SECURITY.md)).
