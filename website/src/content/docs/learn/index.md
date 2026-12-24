---
title: "From zero to evic"
description: "From zero to evic, a course in ten short lessons that takes you from nothing installed to tests that say which events a service published, and which it did not."
---
A course in ten short lessons. You start with nothing installed and
finish able to catch the events a service publishes, ask precise
questions about them, prove that something did not happen, check
payloads against their contracts, and do all of it from a test, a
pipeline or an AI agent. Most lessons run against `evic demo`, the
made-up payments service that ships inside evic, so you need no bus, no
account and no network to follow along.

## How the lessons work

Each lesson is one page with the same shape, so you always know where you
are:

| Section | What it is for |
| --- | --- |
| **Goal** | One sentence: what you can do when you finish. |
| **You will need** | What should be installed and running. |
| **Steps** | Numbered, each with the command to type and the output to expect. Copy, paste, compare. |
| **Checkpoint** | One command whose output proves the lesson took. |
| **Exercise** | One task to do on your own, with a collapsed solution. |
| **Going further** | Links into the reference for the depth the lesson skipped. |

The commands in every lesson are run in CI against the demo, so a lesson
cannot quietly stop working when evic changes. Ids, times and cursors in
the sample output are from one run; yours will differ, and nothing
depends on them.

The lessons use `curl` to ask and [`jq`](https://jqlang.org/) to make the
answers readable. Neither is needed by evic itself: any HTTP client can
ask it.

## Syllabus

| # | Lesson | You will learn |
| --- | --- | --- |
| 1 | [What evic is, and a first look](01-what-is-evic.md) | The problem, installing, `evic demo`, the first question |
| 2 | [Catch your first event](02-first-event.md) | `evic serve`, `POST /v1/ingest`, the envelopes evic reads, `evic tail` |
| 3 | [Ask precise questions](03-asking.md) | `type`, `where`, how values compare, cursors and `since` |
| 4 | [Prove something did not happen](04-absent.md) | `absent`, what `held` means, watching only what an action caused |
| 5 | [Check events against their contracts](05-contracts.md) | AsyncAPI, `--contracts`, `valid` and `errors` |
| 6 | [Listen on a real bus](06-buses.md) | EventBridge, SNS, Kafka, NATS and RabbitMQ; what evic creates and removes |
| 7 | [Assert on events from apic](07-apic.md) | `evic init --apic`, the phrases, a feature that passes |
| 8 | [Mock a publisher](08-mock.md) | `evic mock`, payloads built from a contract, the event a test needs |
| 9 | [Work with agents](09-agents.md) | `evic mcp`, `evic init --agents` and the Agent Skills, errors a script can read |
| 10 | [Run it in a pipeline](10-ci.md) | `evic check`, a step that starts evic, waits for it and stops it, `setup-evic` |

Start with [lesson 1](01-what-is-evic.md).

## Writing a lesson

Contributions are welcome. [Writing a lesson](https://github.com/hungovercoders/evic/blob/main/docs/learn/_template.md)
is the page template, with the rules every lesson follows.
