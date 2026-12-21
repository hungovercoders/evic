# Working in this repository

evic is a Go CLI that catches events and serves what it heard over HTTP,
for humans and AI agents. Any HTTP client can ask it; [apic](https://apic.sh/)
is the one it has a ready-made integration for. This file carries what most tasks need; the routes at
the end say when to open anything else. `CLAUDE.md` is `@AGENTS.md`.

## Layout

`cmd/evic` is the entry point; `internal/broker` is the adapter interface
every bus sits behind, with `webhook` (events delivered over HTTP),
`eventbridge` and `sns` (a temporary SQS queue, over the signed HTTPS
client in `aws`), `nats` (a subscriber), `kafka` (a reader of topics) and
`rabbitmq` (a queue bound to exchanges), each over its own
client, beneath it; `internal/envelope` reads a bus message as an event, CloudEvents and
EventBridge alike; `internal/filter` is the `where` syntax;
`internal/store` holds the events with their cursors and absent windows;
`internal/contracts` reads AsyncAPI 3 documents and validates payloads;
`internal/server` is the HTTP API; `internal/cli` holds the commands (one
file per command, plus `events.http`, the file `evic init --apic` writes)
and the error catalogue; `internal/ui` the terminal UI of `evic ui`; `internal/demo` the service behind `evic demo`; `internal/mock` the publisher of `evic mock`; `internal/check` the reader behind `evic check`; `internal/mcp` the protocol of `evic mcp`;
`skills/` the Agent Skills `evic skill` installs; `setup-evic/` the
GitHub Action; `website/public/schemas/` the
generated JSON Schemas of the API's bodies; the generators are under
`scripts/`;
`examples/payments` is the sample project the integration test runs, with
its API under `api/`; `scripts/integration` is that test; `website/` is
the documentation site, its pages under `src/content/docs/` and the course under `learn/`; `docs/` is
reference for working on evic.

Two things worth knowing: evic never imports apic and apic knows nothing
of evic (the HTTP API in the site's `http-api.md` is the only contract between
them), and the AsyncAPI reader is a hand-written walker, not a library.

## Commands

- `task build` / `go build -o bin/evic ./cmd/evic`
- `task test` / `go test ./...`: tests use `net/http/httptest`, no network needed
- `task test:integration`: starts the AWS Emulator, the example API and evic on its bus, and has apic run `examples/payments` against them; needs `apic` on PATH (or `APIC` set to its path), and `aws-emulator` on PATH or Docker
- `task lint`: gofmt, go vet, golangci-lint (config in `.golangci.yml`); `task fmt` actually formats the tree (`lint` only checks)
- `task race`, `task cover`, `task vuln`: the race detector, `coverage.out` with a per-package summary, govulncheck
- `task check`: most of what CI runs — lint, test, race and licences
- `task ss:hygiene:test`: the slopstopper hygiene suite, which the pre-push hook runs once `git config core.hooksPath .githooks` is set; `task --list` shows every `ss:*` check
- Generated files each have a task and a test that fails when they are stale: `task docs:cli` (the last section of the site's `cli.md`), `task docs:errors` (the site's `errors.md`), `task docs:changelog` (the site's `changelog.md` and the version the docs' examples pin, after any edit to `CHANGELOG.md`), `task schemas`, `task skill` (the skill's cheat sheet)
- `task example:init`: rewrites `examples/payments/events.http` from `evic init --apic`; a test fails when it is stale

## Conventions

- The HTTP API under `/v1` is a public contract, and `events.http` files in other people's repositories depend on it. Within `/v1` a change may only add. `internal/server/contract_test.go` pins every response byte for byte: a change to an existing expectation there is a breaking change and belongs under `/v2`. Document any addition in the site's `http-api.md` in the same change.
- New commands need a section in the site's `cli.md` and a line in the site's `cheatsheet.md`; a new or changed flag needs its row there and `task docs:cli`.
- A new error gets a code from the catalogue: `usagef(CodeX, …)` or `failf(CodeX, …)`, never a bare error; a new code needs an entry in `Catalogue` and a case in `internal/cli/errors_test.go`, which runs a real command for every code.
- The `where` syntax is part of that contract. New operators arrive as new parameters, never as new syntax inside `where`.
- Broker code stays behind `broker.Adapter`. An adapter moves bytes and nothing else: reading an envelope is `internal/envelope`'s job, so every bus shares one reading. Nothing outside `internal/broker/<name>` may import a broker's SDK.
- Exit codes (0 ok, 1 failed, 2 usage) and `--json` output are a public contract too, written down in the site's `agents.md`. Every command works non-interactively; `evic ui` is the single, deliberate exception: it is interactive, has no `--json`, and exits 2 when it has no terminal. It is tested through `Update` and `View`, driven by `Press` and `Resize` in `internal/ui/headless.go`, and has its own terminal layer rather than a TUI framework. `serve` and `tail` run until interrupted and must clean up and exit 0 on Ctrl-C.
- A change a user would notice gets a line under Unreleased in `CHANGELOG.md`: the release's notes are that section.
- A flag's usage text must not contain backticks: cobra reads the first backticked word as the value's name (a test checks).
- Keep the dependency list small: prefer a few hundred lines of code over a large SDK, written from the spec rather than copied from another project. Permissive licences only (MIT, BSD, Apache-2.0). Check the stripped binary size with `task build && ls -la bin/evic` when adding a dependency.
- Add a test next to any filter, envelope, store or contracts change.
- `examples/payments/events.http` is exactly what `evic init --apic` writes; edit `internal/cli/events.http` and run `task example:init`.
- Prose is British English, and codespell runs over the whole tree in CI. Keep `LICENSE` at the root: CI's `licences` job fails without it.

## Routes: read before you act

| When you are… | Do this |
| --- | --- |
| changing a route, a parameter, a response field, an error code or the `where` syntax | Read [the site's http-api.md](website/src/content/docs/http-api.md): the contract, and what may and may not change within `/v1` |
| writing or changing a `where` condition | Read [the site's where.md](website/src/content/docs/where.md): paths, how values compare, quoting and URL encoding |
| changing what `valid` and `errors` mean | Read [the site's validation.md](website/src/content/docs/validation.md): how an event finds its AsyncAPI message and what each verdict means |
| adding or changing a command or a flag | Read [the site's cli.md](website/src/content/docs/cli.md): every command, its flags and what it prints |
| adding an adapter, a command or an envelope, or touching `--json` or an exit code | Read [docs/architecture.md](docs/architecture.md): the package map, an event's path through them and the adapter interface |
| changing how a bus is listened to, what happens when a connection ends, or `--reconnect` | Read [docs/adapters.md](docs/adapters.md): each adapter on the wire, and how a stopped one is replaced |
| editing the site, a generated page or the address the binary links to | Read [docs/docs-site.md](docs/docs-site.md): the layout, the link contract and how it is published |
| changing a workflow or a linter setting, adding a `//nolint`, or fixing a failing slopstopper check | Read [docs/ci.md](docs/ci.md): what CI runs, why each linter is on, and the quality suite's config |
| adding a dependency, or touching a licence or notices file | Read [docs/licensing.md](docs/licensing.md): the permissive-only rule and the notices generator |
| cutting a release, or changing the installers | Read [docs/releasing.md](docs/releasing.md): signing, SBOMs and the archive names the installers depend on |

For any task not covered above, read [docs/README.md](docs/README.md) for the routing table for every doc in this repo.
