# CI and linting

What the workflows run and why each linter is on. `task check` is the
local equivalent of `ci.yml`, bar the integration job.

## The Go linters

- `.golangci.yml` runs the standard set plus `bodyclose`, `copyloopvar`,
  `errorlint`, `gosec`, `misspell` and `unparam`: the list apic runs, kept
  the same so the two trees read alike.
- A `//nolint` needs a reason on the same line saying why the
  call is safe. The existing ones mark deliberate decisions — reading the
  contracts directory the user named, writing `events.http` as a file an
  editor opens — and are the place to look before adding another.
- `errorlint` is on because exit codes are a public contract: `App.Run`
  uses `errors.As` to tell a usage mistake (2) from a failure (1), so
  wrapping an error cannot silently change the code.

## The workflows

- `ci.yml` runs the tests on Linux, macOS and Windows (the race detector
  on Linux only), the lint job (gofmt, go vet, golangci-lint and
  `codespell` over the whole tree), govulncheck, the licences check, a
  coverage job that uploads `coverage.out`, and the integration job.
- The **integration** job is `task test:integration`: it installs apic
  with apic's `setup-apic` action, then `scripts/integration` builds evic and
  the example API, starts both and has apic validate, format-check and
  run `examples/payments` against them. It is the one job that needs the
  network, to fetch apic.
- CodeQL runs weekly and per pull request. Dependabot watches `gomod` and
  `github-actions` weekly.
- `release.yml` runs on a version tag; see [releasing.md](releasing.md).
- Workflows declare `permissions: contents: read` at the top and widen
  only where a job needs it (`codeql.yml` for security-events,
  `release.yml` for the release upload and the signing identity).

## The slopstopper quality suite

apic runs the [slopstopper](https://github.com/hungovercoders/slopstopper)
suite (`ss-*.yml`, `Taskfile.ss.yml`). evic does not have it yet: the
installer writes some forty files and wants its own commit and a local
verification pass, so it is a change of its own. The `library` profile is
the one to install; evic has no site for the browser checks to visit.
When it lands, this section says how it is configured.
