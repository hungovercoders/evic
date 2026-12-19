<p align="center"><img src="website/src/assets/logo.svg" width="72" alt=""></p>
<h1 align="center">evic</h1>

<p align="center"><strong>Catch events, ask about them over HTTP.</strong> evic listens on Amazon EventBridge and SNS, Kafka, NATS, RabbitMQ or a webhook and keeps what it heard, so a test can say "this command caused that event" with any HTTP client.</p>

<div align="center">

[![CI](https://github.com/hungovercoders/evic/actions/workflows/ci.yml/badge.svg)](https://github.com/hungovercoders/evic/actions/workflows/ci.yml) ![Go 1.26+](https://img.shields.io/badge/go-1.26%2B-00ADD8) [![MIT licence](https://img.shields.io/badge/licence-MIT-7c5cff)](LICENSE)

</div>

<p align="center"><picture><source media="(prefers-reduced-motion: reduce)" srcset="website/public/assets/evic-demo-poster.svg"><img src="website/public/assets/evic-demo.svg" width="820" alt="evic serve"></picture></p>

```sh
evic serve --bus payments   # or SNS, Kafka, NATS, RabbitMQ
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'
curl 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=3s'
```

## Install

There is no release yet, so:

```sh
go install github.com/hungovercoders/evic/cmd/evic@latest         # Go 1.26+
```

## What it does

- **`evic serve --bus payments`** listens on an Amazon EventBridge bus,
  `--sns` on an SNS topic, `--kafka` on Kafka topics, `--nats` on NATS subjects, `--rabbitmq` on
  RabbitMQ exchanges; with none, events are posted to `/v1/ingest`.
- **`/v1/events`** answers by `type`, `where=<path>:<value>` and since
  a cursor; `absent=3s` asks that nothing matching turns up.
- **One shape.** CloudEvents and EventBridge events both put the
  payload under `data`.
- **Contracts.** `--contracts <dir>` checks payloads against AsyncAPI 3.
- **`evic ui`** adds a screen, **`evic tail`** prints JSON lines, **`evic demo`** needs no setup, **`evic mock`** publishes from your contracts.
- **For agents**: `evic init --agents` (skills, MCP), a code on every error.

## With apic

`evic init --apic` writes `events.http` into an
[apic](https://apic.sh/) project, and a feature asserts on events:

```gherkin
When the payment is settled
Then a PaymentSettled event is published for paymentId "{{paymentId}}"
```

## Documentation

[hungovercoders.github.io/evic](https://hungovercoders.github.io/evic/)
has the commands, the HTTP API and the `where` syntax.
[examples/payments](examples/payments) is a whole project.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) first, [AGENTS.md](AGENTS.md) if you
are an AI agent, and [docs/README.md](docs/README.md) for the routing table.
Report a security problem privately ([SECURITY.md](SECURITY.md)).
