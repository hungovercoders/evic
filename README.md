<p align="center"><img src="website/src/assets/logo.svg" width="72" alt=""></p>
<h1 align="center">evic</h1>

<p align="center"><strong>Catch events, ask about them over HTTP.</strong> evic listens on Amazon EventBridge and SNS, Apache Kafka, NATS, RabbitMQ or a webhook and keeps what it heard, so a test can say "this command caused that event" with any HTTP client.</p>

<div align="center">

[![CI](https://github.com/hungovercoders/evic/actions/workflows/ci.yml/badge.svg)](https://github.com/hungovercoders/evic/actions/workflows/ci.yml) [![Docs](https://github.com/hungovercoders/evic/actions/workflows/docs.yml/badge.svg)](https://evic.sh/) [![Latest release](https://img.shields.io/github/v/release/hungovercoders/evic?color=2dd4bf&label=release)](https://github.com/hungovercoders/evic/releases/latest) ![Go 1.26+](https://img.shields.io/badge/go-1.26%2B-00ADD8) [![MIT licence](https://img.shields.io/badge/licence-MIT-2dd4bf)](LICENSE)

</div>

<p align="center"><picture><source media="(prefers-reduced-motion: reduce)" srcset="website/public/assets/evic-demo-poster.svg"><img src="website/public/assets/evic-demo.svg" width="820" alt="evic serve"></picture></p>

```sh
evic serve --bus payments
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'
curl 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=3s'
```

## Install

```sh
brew install hungovercoders/tap/evic
```

[Other ways to install](https://evic.sh/getting-started/#install).

## What it does

- **`evic serve`** listens with `--bus` (EventBridge), `--sns`, `--kafka`,
  `--nats`, `--rabbitmq` or `--cloudflare-queue`; with none, post to
  `/v1/ingest`.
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

[evic.sh](https://evic.sh/)
has the commands, the HTTP API and the `where` syntax.
[examples/payments](examples/payments) is a whole project.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) first, [AGENTS.md](AGENTS.md) if you
are an AI agent, and [docs/README.md](docs/README.md) for the routing table.
Report a security problem privately ([SECURITY.md](SECURITY.md)).

## Pipeline status

<details>
<summary>Checks on main</summary>

[![slopstopper](https://img.shields.io/badge/quality-slopstopper-2c7be5?style=flat-square)](https://slopstopper.dev/)

### 🔒 Security
[![DAST](https://github.com/hungovercoders/evic/actions/workflows/ss-security-dast-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-security-dast-check.yml)
[![HTTPS Redirect](https://github.com/hungovercoders/evic/actions/workflows/ss-security-https-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-security-https-check.yml)
[![Licences](https://github.com/hungovercoders/evic/actions/workflows/ss-security-licences-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-security-licences-check.yml)
[![SAST](https://github.com/hungovercoders/evic/actions/workflows/ss-security-sast-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-security-sast-check.yml)
[![Secrets](https://github.com/hungovercoders/evic/actions/workflows/ss-security-secrets-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-security-secrets-check.yml)
[![Dependency CVEs](https://github.com/hungovercoders/evic/actions/workflows/ss-security-vulnerability-all-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-security-vulnerability-all-check.yml)
[![Dependency Review](https://github.com/hungovercoders/evic/actions/workflows/ss-security-vulnerability-new-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-security-vulnerability-new-check.yml)

### 🧹 Hygiene
[![Auto-label PRs](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-auto-label-pr.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-auto-label-pr.yml)
[![Complexity](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-complexity-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-complexity-check.yml)
[![CSP Exceptions](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-csp-exceptions-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-csp-exceptions-check.yml)
[![Docs Accuracy](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-docs-accuracy-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-docs-accuracy-check.yml)
[![Docs Size](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-docs-size-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-docs-size-check.yml)
[![Docs Structure](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-docs-structure-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-docs-structure-check.yml)
[![Entry Files](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-entry-files-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-entry-files-check.yml)
[![Privacy Statement](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-privacy-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-hygiene-privacy-check.yml)

### ✅ Reliability
[![Accessibility](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-accessibility-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-accessibility-check.yml)
[![Broken Links](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-broken-links-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-broken-links-check.yml)
[![Core Web Vitals](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-core-web-vitals.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-core-web-vitals.yml)
[![E2E](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-e2e-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-e2e-check.yml)
[![llms.txt](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-llms-txt-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-llms-txt-check.yml)
[![robots.txt](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-robots-txt-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-robots-txt-check.yml)
[![SEO](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-seo-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-seo-check.yml)
[![Sitemap](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-sitemap-check.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-sitemap-check.yml)
[![Smoke](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-smoke-tests.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-reliability-smoke-tests.yml)

### 🤖 Operational
[![Deployed Checks](https://github.com/hungovercoders/evic/actions/workflows/ss-cloudflare-deployed.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-cloudflare-deployed.yml)
[![Workflow Failures](https://github.com/hungovercoders/evic/actions/workflows/ss-workflow-failure-issue.yml/badge.svg?branch=main)](https://github.com/hungovercoders/evic/actions/workflows/ss-workflow-failure-issue.yml)

</details>
