# Changelog

What changed in each release of evic, newest first. A release's notes on GitHub are its section here, as written. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html): the HTTP API under `/v1`, the `where` syntax, `--json` output and exit codes are the public contract.

## Unreleased

### Added

- `evic serve` listens for events delivered to `POST /v1/ingest`, keeps the latest in memory (`--buffer`, 1000 by default) and answers questions about them. CloudEvents, structured or binary mode, and EventBridge events are both read, and either way the payload is under `data`.
- The HTTP API: `GET /v1/events` filtered by `type`, by `where=<path>:<value>` (repeatable, ANDed) and by `since=<cursor>`; `absent=<window>` asks that nothing matching turns up; `POST /v1/events/search` takes the same query as a JSON body, for values a URL would need encoding for; `GET /v1/health`. [docs/http-api.md](docs/http-api.md) is the contract.
- `--contracts <dir>` validates each event's payload against the AsyncAPI 3 message named after its type, and reports the verdict as `valid` and `errors`.
- `evic tail` prints events as JSON lines as they arrive.
- `evic init --apic` writes `events.http` into an apic project, with step phrases for "a {type} event is published for {field} {value}" (polling with `# @retry`) and "no {type} event is published for {field} {value}".
- `examples/payments`: an API that publishes `PaymentSettled`, its contract, and a feature that `apic test` runs against evic; `task test:integration` runs it.
