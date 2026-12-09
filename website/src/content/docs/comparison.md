---
title: evic and the alternatives
description: "How evic compares with the other ways of testing that a service published an event, and when one of them is the better choice."
---

There are several ways to test that a service published an event. evic
is one, and not always the right one. This page is about the approaches
rather than particular products, which change faster than a page can
keep up with.

## What evic is

A process that listens on the bus your service really publishes to,
keeps what it hears, and answers questions over HTTP. Three things
follow from that shape:

- **The test needs no broker client.** It asks with whatever makes HTTP
  requests, in any language, the same way on every bus.
- **It tests the real path.** The event went through the real bus, with
  the real serialisation, routing and permissions.
- **"Nothing was published" is a question it can answer**, by watching
  for a window (`absent=3s`), and it checks payloads against an AsyncAPI
  contract on the way through.

## The alternatives

| Approach | Good at | Where evic differs |
| --- | --- | --- |
| **A consumer written into the test**, with the broker's client library | Full control; nothing extra to run; the only way to assert on broker details such as partitions, keys and offsets | Each test suite writes the subscribe, collect, wait and time out logic again, per bus and per language. evic is that logic, once, behind HTTP |
| **A mock or in-memory fake** of the publisher or the bus | Fast, no infrastructure, ideal for unit tests | A mock proves the code called the publisher. It does not prove an event reached the bus in the shape consumers expect. evic sits at the other end of that gap |
| **The broker's own command-line tools**, tailing a topic or a subject | Looking at traffic by hand; always available | They print; they do not answer. A test still has to parse output and decide when to stop waiting. `evic tail` is the equivalent for looking, `evic serve` for asking |
| **Consumer-driven contract testing** | Proving, without running both sides together, that a producer and its consumers agree on a message | It checks compatibility between services. evic checks that a particular action produced a particular event, and validates it against the contract while it is there. The two go together |
| **A schema registry** with compatibility rules | Stopping an incompatible schema from being registered at all | It guards the schema, not the behaviour: it cannot say whether settling a payment published anything. evic reads AsyncAPI documents from a directory and does not talk to a registry |
| **A webhook inspection service** | Seeing what a third party posts to you, from anywhere | Those are hosted and for a person to look at. evic runs on your machine or in CI, takes events from a bus as well as over HTTP, and is asked by a program |
| **Tracing and log search** | Finding out what happened in a running system, across services | Built for production and investigation, with retention and sampling. evic is for a test's yes or no, a second after the action |

## When evic is the wrong tool

- **Unit tests.** If a mock will do, use the mock: it is faster and
  needs nothing running.
- **Assertions about the broker itself**: which partition, which key,
  exactly-once delivery, ordering guarantees. evic reports events, not
  how they travelled, and it reads Kafka keys not at all.
- **Binary payloads behind a schema registry.** evic does not decode
  Avro or Protobuf.
- **Production.** It keeps a bounded buffer in memory and has no
  authentication; see [the questions](faq.md#can-i-use-it-in-production).
- **Load testing.** It is one listener with a buffer of a thousand
  events by default, not a sink for a firehose.
- **A bus it has no adapter for**, unless that bus can deliver over
  HTTP to `/v1/ingest`.

## When it fits

- An end-to-end or integration test has to say "this request caused
  that event", or "and did not cause that one".
- The team's tests are in more than one language, or on more than one
  bus, and the event assertions should read the same everywhere.
- You want a payload checked against its AsyncAPI contract as part of
  the same test.
- You are developing against a bus and want to watch what goes by:
  [`evic ui`](cli.md#evic-ui) and `evic tail`.
- An AI agent is doing the work and needs to check its own change
  published what it should: [For agents and scripts](agents.md).

## evic and apic

[apic](https://apic.sh/) runs `.http` request files, as tests and as
Gherkin. evic gives those tests something to ask about events. They are
separate tools that share one HTTP API and nothing else: apic works
without evic, and evic works with any HTTP client. Together, a feature
file can describe a command and its consequence in one scenario.
