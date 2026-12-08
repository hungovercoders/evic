# Changelog

What changed in each release of evic, newest first. A release's notes on GitHub are its section here, as written. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html): the HTTP API under `/v1`, the `where` syntax, `--json` output and exit codes are the public contract.

## Unreleased

### Added

- A documentation site, built from `website/`: getting started, the HTTP API, the `where` syntax, validation, the commands, the errors and the cheat sheet. Error hints and the skill link to it.
- `hungovercoders/evic/setup-evic` installs a pinned, checksum-verified evic on a GitHub Actions runner.
- Releases also carry deb, rpm and apk packages, a container image at `ghcr.io/hungovercoders/evic` and a Homebrew cask (`brew install hungovercoders/tap/evic`).
- `evic mcp` serves what evic heard to an AI agent as Model Context Protocol tools, `events` and `health`, asking a running `evic serve`.
- `evic skill` prints the evic Agent Skill and `evic skill install` writes it into a project's `.claude/skills` and `.agents/skills`.
- Every error a command reports carries a stable code (`E101`, `E202`, …), with a hint and a link; [the errors page](https://hungovercoders.github.io/evic/errors/) lists them. With `--json` the error object gains `code`, `hint` and `docs` beside `error` and `exit`.
- JSON Schemas for the API's answers, an event, the search body and the `--json` error object, in `schemas/`.
- Man pages in the release archives, and a one-page [cheat sheet](https://hungovercoders.github.io/evic/cheatsheet/).
- `evic ui` is `evic serve` with a full-screen terminal UI: it listens and answers the HTTP API exactly as `serve` does, and lists events as they arrive, each marked against its contract, with the one under the cursor opened beside the list. `/` filters by text or by a `where` condition, `i` shows only events that break their contract. It needs a terminal and has no `--json`; without one it exits 2 with `E109`.
- `evic serve --rabbitmq <url> --exchange <exchange>` and `evic tail --rabbitmq <url> --exchange <exchange>` listen on a RabbitMQ broker instead of `POST /v1/ingest`: evic binds a queue of its own to each exchange, with each `--routing-key` given (`#` by default), so no other consumer loses a message to it, and the broker deletes the queue when evic stops. The virtual host and credentials go in the address (`amqp://user:password@host/vhost`) or in `RABBITMQ_USER` and `RABBITMQ_PASSWORD`; `amqps://` and `RABBITMQ_CA` cover TLS. A message that is not a CloudEvent is read whole as the payload with its routing key as its type, and binary-mode CloudEvents are read from `cloudEvents:` headers as well as `ce-` and `ce_`.
- `evic serve --kafka <brokers> --topic <topic>` and `evic tail --kafka <brokers> --topic <topic>` read Kafka topics instead of `POST /v1/ingest`: every partition, from where it ends when evic starts, with no consumer group and nothing left on the cluster. TLS with `tls://host:port`, SASL PLAIN or SCRAM from `KAFKA_USERNAME` and `KAFKA_PASSWORD`; gzip, snappy and lz4 batches are read, zstd is not. A message that is not a CloudEvent has its topic as its type, and a binary-mode CloudEvent is read from Kafka's `ce_` headers. evic speaks the protocol itself, as it does NATS's.
- `evic serve --nats <url>` and `evic tail --nats <url>` listen on a NATS server instead of `POST /v1/ingest`: evic subscribes to every subject, or to each `--subject` given, and creates nothing on the server. Credentials go in the address or in `NATS_USER` and `NATS_PASSWORD`, or `NATS_TOKEN`; `tls://` and `NATS_CA` cover TLS. A message that is not a CloudEvent is read whole as the payload with its subject as its `type`. Core NATS only: no JetStream history, and no NKey or `.creds` authentication yet. A new error code, E107, covers an address or subject that cannot be used.
- `evic serve --bus <name>` listens on an Amazon EventBridge bus instead of `POST /v1/ingest`. It puts a temporary rule and SQS queue on the bus, named `evic-<random>`, is ready only once a probe event has come back through them, and removes them on Ctrl-C and `SIGTERM`. `--pattern <file>` narrows it to an EventBridge event pattern; the default is every event. `evic tail <bus>` prints the bus's events as JSON lines. [The commands page](https://hungovercoders.github.io/evic/cli/#listening-on-a-bus) has the settings it reads and the IAM permissions it needs.
- AWS is reached with the standard settings (`AWS_REGION`, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` or static keys in the shared credentials file, `AWS_PROFILE`, `AWS_ENDPOINT_URL`, `AWS_CA_BUNDLE`), so an emulator works as AWS does. There is no AWS SDK in the binary; SSO, assumed-role and instance credentials are not read yet.
- `evic serve` listens for events delivered to `POST /v1/ingest`, keeps the latest in memory (`--buffer`, 1000 by default) and answers questions about them. CloudEvents, structured or binary mode, and EventBridge events are both read, and either way the payload is under `data`.
- The HTTP API: `GET /v1/events` filtered by `type`, by `where=<path>:<value>` (repeatable, ANDed) and by `since=<cursor>`; `absent=<window>` asks that nothing matching turns up; `POST /v1/events/search` takes the same query as a JSON body, for values a URL would need encoding for; `GET /v1/health`. [The HTTP API page](https://hungovercoders.github.io/evic/http-api/) is the contract.
- `--contracts <dir>` validates each event's payload against the AsyncAPI 3 message named after its type, and reports the verdict as `valid` and `errors`.
- `evic tail` prints events as JSON lines as they arrive.
- `evic init --apic` writes `events.http` into an apic project, with step phrases for "a {type} event is published for {field} {value}" (polling with `# @retry`) and "no {type} event is published for {field} {value}".
- `examples/payments`: an API that publishes `PaymentSettled` to an EventBridge bus with `PutEvents`, its contract, a feature that `apic test` runs against evic listening on that bus, and a compose file for the AWS Emulator; `task test:integration` runs it.

### Changed

- On a terminal, `evic serve` colours the lines it logs: the event's type, and `valid` in green or `INVALID` in red. `NO_COLOR`, a pipe and `--json` leave them as they were.
- evic's own description leads with what it does (catch events, ask about them over HTTP with any client), and apic is presented as an integration: in `evic --help`, the README and the site.
