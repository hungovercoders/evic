# CI and linting

What the workflows run and why the linters are on. `task check` runs
most of `ci.yml` locally: lint, test, race and licences. CI adds
codespell (`task docs:check`), govulncheck (`task vuln`) and the
integration job.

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
- The **learn** job is `task learn:check`: it runs every marked command
  of the course against `evic demo`, with apic installed for the lesson
  that uses it ([docs-site.md](docs-site.md#the-course)).
- The **tapes** job is `task tapes:check` and `task episodes:check`: it
  installs vhs and validates the course's tapes and its episodes' shot
  lists, recording nothing, and fails on an episode whose shot list or
  lesson changed since its last build wrote `learn/episodes/recorded.json`
  ([docs-site.md](docs-site.md#the-recordings)).
- The **integration** job is `task test:integration`: it installs apic
  with apic's `setup-apic` action, then `scripts/integration` starts the
  AWS Emulator, builds evic and the example API, starts the API
  publishing to a bus and evic listening on it, and has apic validate,
  format-check and run `examples/payments` against them. It then has
  evic listen on an SNS topic in the emulator, standard and FIFO, and
  runs the example's `@mock` scenarios against `evic mock`. It is the one
  job that needs the network: to fetch apic, and to build the emulator's
  image from `examples/payments/compose.yaml`, which downloads AWS's
  package (some 300 MB). The script uses an `aws-emulator` on PATH in
  preference to Docker; `EVIC_EMULATOR` picks one.
- The **image** job builds the release's `Dockerfile` for amd64 and
  checks the image: it reports its version, runs as a user who is not
  root, carries the TLS roots and the licences, and its default command
  answers `/v1/health` on the published port.
- The **packages** job runs the release's GoReleaser config as a
  snapshot (nothing signed or published; `task snapshot` is the local
  equivalent), then installs the deb on Ubuntu, the rpm on Fedora and
  the apk on Alpine, and checks that all six packages are in the
  checksums and that the Homebrew cask renders and installs only what
  its archive contains. Both jobs pull base images from Docker Hub.
- Actions are pinned to a commit, with the version beside it, apic's
  own `setup-apic` included: Dependabot moves it to each new apic
  release, so the integration test still follows apic, one reviewed
  pull request at a time.
- CodeQL runs weekly and per pull request. Dependabot watches `gomod`,
  `github-actions` (the workflows and `setup-evic`), `docker` and the
  site's `npm` weekly. It leaves the suite's local actions under
  `.github/actions/ss-*/` alone: the installer would undo a bump there,
  so their pins move in slopstopper. What it cannot move is pinned by
  hand: goreleaser's version in `release.yml`, `govulncheck` in `ci.yml`,
  vale and its checksum in `docs.yml` and Claude Code in `agent-eval.yml`.
- `release.yml` tags a release when a dated section of `CHANGELOG.md`
  reaches `main`, and releases on the version tag; see
  [releasing.md](releasing.md).
- `docs.yml` runs Vale over the prose and, on pull requests, lychee over
  the external links, then builds the documentation site, which checks
  its internal links. Cloudflare publishes it; see
  [docs-site.md](docs-site.md).
- `action-test.yml` runs `setup-evic` on each OS, against the latest
  release, when `setup-evic/`, an installer or the workflow changes;
  `release.yml` calls it after publishing, against the tag it released.
- `installers.yml` runs when `install.sh` or `install.ps1` changes: it
  serves a build of the commit from a local mirror, installs from it
  with each script, then tampers with the checksum and checks that the
  script refuses and writes nothing. It needs no release, which
  `action-test.yml` does.
- `agent-eval.yml` runs monthly and on demand: `task agent:eval`, which
  is `scripts/agenteval`. For each task in `skills/*/evals/evals.json`
  it starts `evic demo`, makes a fresh project outside the repository,
  and has the Claude Code CLI do the task there, once with the skill
  installed and once without (for `event-design` and `event-security` the baseline has
  the `evic` skill, so the difference is what the skill knows). It scores
  what the agent did: whether the eval's `verify` command exits 0 and
  prints what it should, which files changed, how often evic was run or
  asked and how often it refused. A with-skill run that fails turns the
  job red. It makes real model calls, so it is not part of `task check`,
  and it does nothing without the `ANTHROPIC_API_KEY` secret. Run it by
  hand after changing a `SKILL.md` or an agent-facing output.
- Workflows declare `permissions: contents: read` at the top and widen
  only where a job needs it (`codeql.yml` for security-events,
  `release.yml` for the release upload and the signing identity).

## The slopstopper quality suite

The `ss-*.yml` workflows, the `task ss:*` shims in `Taskfile.ss.yml`, the
composite actions under `.github/actions/ss-*/` and the two
`.claude/skills/slopstopper-*` playbooks come from
[slopstopper](https://github.com/hungovercoders/slopstopper) and are
refreshed wholesale by its installer, so customise `.slopstopper.yml`,
never those files. `mise.toml` pins the CLI, `task` and Node for CI and
local runs alike; `.ss/.workflows-installed` records which workflows the
installer put in place, so a deliberately deleted one does not come back.

- The profile is `ui`, for the documentation site under `website/`. On
  top of hygiene (docs size, structure and accuracy, the entry files,
  complexity, PR labels, the CSP exceptions, the privacy statement) and
  security (SAST, secrets, vulnerabilities, licences) that brings the
  browser checks (smoke, end-to-end, accessibility, SEO, broken links,
  Core Web Vitals, the sitemap, `robots.txt`, `llms.txt`), DAST and the HTTPS check.
  There is no API to probe, so the API checks are not installed.
- On a pull request and a push the browser checks build the site with
  the root `package.json`'s `build` script and serve `website/dist`
  (`SERVE_ROOT` in `mise.toml`) at `localhost:8080`. On a schedule and
  after a deploy they audit the deployed site: `urls.production`
  (`https://evic.sh`) for `main`, and a pull request's Cloudflare
  preview. Workers Builds raises no GitHub deployment, so
  `ss-cloudflare-deployed.yml` starts them when Cloudflare's check run
  succeeds.
- The local server sends `website/dist/_headers` as Cloudflare does, so
  the checks see the same Content-Security-Policy and the share image's
  `Cross-Origin-Resource-Policy` on a pull request as on the live site.
- The doc-updater workflows are deleted and listed under
  `workflows.disabled`: they need a `COPILOT_GITHUB_TOKEN` secret, and
  without one the weekly run fails on `main`.
- The hygiene checks hold the docs to a shape: `AGENTS.md` under 2,000
  tokens and `README.md` under 600, every file in `docs/` under 300 lines
  and routed from `docs/README.md`, and no function above a cyclomatic
  complexity of 15. When one fails, split the doc or the function; do not
  raise the limit.
- `task ss:hygiene:test` runs the static hygiene checks, and the pre-push
  hook runs the same once `git config core.hooksPath .githooks` is set.
