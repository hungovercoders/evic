# Contributing

Thanks for looking. Issues and pull requests are welcome. Everyone taking
part is expected to follow the [code of conduct](CODE_OF_CONDUCT.md).

If you are an AI agent working in this repository, read
[AGENTS.md](AGENTS.md) instead — it is the same ground in more detail, plus
the layout and the conventions that are easy to break. How an event flows
through the packages, and the checklists for adding an adapter or a
command, are on the [architecture page](docs/architecture.md).

## Getting set up

You need Go (the version in `go.mod`) and, for the shortcuts below,
[Task](https://taskfile.dev).

```sh
git clone https://github.com/hungovercoders/evic
cd evic
git config core.hooksPath .githooks   # the pre-push hygiene gate (task ss:hygiene:test)
task build          # -> bin/evic
task test
```

No network is needed: the tests run against `net/http/httptest` servers.

```sh
task --list             # every task, with descriptions
task check              # most of what CI runs: lint, test, race, licences
task test:integration   # apic runs examples/payments against evic (needs apic on PATH)
```

Run `task check` before opening a pull request. CI adds codespell
(`task docs:check`), govulncheck and the integration test, so a green run
locally usually means a green run there.

## What makes a change easy to accept

- **A test next to it.** Filter, envelope, store and contracts changes
  especially. A good test is one that fails without the fix — worth
  actually checking by reverting the fix and watching it go red.
- **Docs updated in the same change.** A route, a parameter, a response
  field or an error code needs [website/src/content/docs/http-api.md](website/src/content/docs/http-api.md); a
  command or a flag needs [website/src/content/docs/cli.md](website/src/content/docs/cli.md).
- **A line in the changelog.** A change a user would notice gets a line
  under Unreleased in [CHANGELOG.md](CHANGELOG.md), in the same pull
  request, one line per bullet: the file is not hard-wrapped, since a
  release's notes on GitHub are its section as written.
- **A commit message that says why.** What changed is in the diff; the
  reason is not.

## Conventions that are easy to trip over

- **The HTTP API only grows.** `events.http` files in other repositories
  depend on `/v1`. `internal/server/contract_test.go` pins every response;
  if a change makes you edit an existing expectation there, it is a
  breaking change and belongs under `/v2`.
- **evic never imports apic.** The HTTP API is the only thing they share.
- **Broker code stays behind `broker.Adapter`**, and an adapter does not
  parse events: that is `internal/envelope`'s job.
- **`--json` output and exit codes are a public contract.**
- **Every command works non-interactively**, and `serve` and `tail` clean
  up and exit `0` on Ctrl-C.
- **The dependency list stays small.** A few hundred lines of code beats a
  large SDK. Check the binary size with `task build && ls -la bin/evic` if
  you add one, and expect to justify it.

## Linting

`.golangci.yml` runs the standard set plus `bodyclose`, `copyloopvar`,
`errorlint`, `gosec`, `misspell` and `unparam`, the list apic runs.

A `//nolint` needs a reason on the same line saying why the
call is safe. The existing ones are the place to look before adding
another.

## Reporting a security problem

Not here — see [SECURITY.md](SECURITY.md). Please do not open a public
issue for a vulnerability.
