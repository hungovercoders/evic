---
title: Getting started
description: Install evic, deliver an event, ask what was heard, then listen on an EventBridge bus, an SNS topic, NATS, Kafka or RabbitMQ and assert on events from apic.
---

evic listens for events and answers questions about them over HTTP. This
page takes you from nothing to a test that says "this command caused that
event". [The course](learn/index.md) covers the same ground a lesson at
a time, with exercises.

## Install

There is no release yet, so for now evic is built from source, with Go
1.26 or later:

```sh
go install github.com/hungovercoders/evic/cmd/evic@latest
evic version
```

## Try it with nothing to hand

Before there is a service or a bus to point evic at, `evic demo` brings
its own: a made-up payments service that publishes an event every
second and a half, and a contract to check them against.

```sh
evic demo        # or evic demo --ui, to watch on a screen
```

In a second terminal, ask what it heard, and that nothing went wrong:

```sh
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'
curl 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=3s'
```

Everything below works against it too. See [`evic demo`](cli.md#evic-demo)
for what it publishes.

## Hear an event

Start evic. With no bus to listen on, events are delivered to it over
HTTP:

```sh
evic serve
```

It listens on `127.0.0.1:4010`. In a second terminal, deliver a
CloudEvent and ask for it back:

```sh
curl -X POST http://127.0.0.1:4010/v1/ingest \
  -H 'Content-Type: application/cloudevents+json' \
  -d '{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"payments-api","data":{"paymentId":"p-1","amount":10.5}}'

curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1'
```

The answer has `count`, a `cursor` and the matching `events`, each with
its payload under `data` whether it arrived as a CloudEvent or as an
EventBridge event. [The HTTP API](http-api.md) is the whole contract, and
[the `where` syntax](where.md) says how a condition picks events.

## Ask that nothing turns up

`absent` turns the question round: watch for a while, and say whether a
match was heard.

```sh
curl 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=3s'
```

`absent.held` is `true` when nothing matching turned up in the window.

## Check events against their contracts

Give evic a directory of AsyncAPI 3 documents and each event says whether
its payload is `valid`:

```sh
evic serve --contracts ./asyncapi
```

[Validation](validation.md) has how an event finds its message and what
each verdict means.

## Listen on a bus

On Amazon EventBridge, evic takes events off the bus itself:

```sh
evic serve --bus payments
```

It puts a temporary rule and queue on the bus, is ready only once events
will be caught, and removes both when it stops.
[Listening on a bus](cli.md#listening-on-a-bus) has the settings it reads
and the permissions it needs. Your tests call the same API either way.

On Amazon SNS, it subscribes a temporary queue to the topic you name by
its ARN:

```sh
evic serve --sns arn:aws:sns:eu-west-2:123456789012:orders
```

See [Listening on an SNS topic](cli.md#listening-on-an-sns-topic).

On NATS, it subscribes to the subjects you name:

```sh
evic serve --nats nats://localhost:4222 --subject 'payments.>'
```

Nothing is created on the server. A message that is not a CloudEvent is
named after its subject, so `type=payments.settled` asks for what was
published there: see [Listening on NATS](cli.md#listening-on-nats).

On Kafka, it reads the topics you name, from where they end when it
starts:

```sh
evic serve --kafka localhost:9092 --topic payments
```

It joins no consumer group and leaves nothing on the cluster. A message
that is not a CloudEvent is named after its topic:
see [Listening on Kafka](cli.md#listening-on-kafka).

On RabbitMQ, it binds a queue of its own to the exchanges you name:

```sh
evic serve --rabbitmq amqp://localhost --exchange payments
```

The queue goes when evic does, and no other consumer loses a message to
it. A message that is not a CloudEvent is named after its routing key:
see [Listening on RabbitMQ](cli.md#listening-on-rabbitmq).

`evic ui` takes the same flags as `evic serve`, bar `--quiet`, and does the same job
with a screen: events are listed as they arrive, and the one under the
cursor is opened beside them. See [the terminal UI](tui.md).

`evic tail payments`, `evic tail --sns …`, `evic tail --nats …`,
`evic tail --kafka …` or `evic tail --rabbitmq …` prints events as JSON lines, for looking rather than testing.

## Assert on events from apic

In an [apic](https://apic.sh/) project:

```sh
evic init --apic
```

writes `events.http`, a file of ordinary requests against evic with step
phrases, so a feature can say:

```gherkin
Scenario: Settling a payment publishes PaymentSettled
  Given I am watching for events
  When the payment is settled
  Then a PaymentSettled event is published for paymentId "{{paymentId}}"
  And no PaymentFailed event is published for paymentId "{{paymentId}}"
```

Wait for `GET /v1/health` to answer `200` before the tests run: an event
published before then may not be caught. The
[payments example](https://github.com/hungovercoders/evic/tree/main/examples/payments)
is all of this in one directory.

## For agents

Every command bar `evic ui` takes `--json`, exits `0`, `1` or `2` by
outcome and never prompts, and every error carries a stable code ([errors](errors.md)).
`evic skill install` writes the Agent Skills into a project (on using
evic, on designing events and on securing them), `evic init --agents`
does that and registers the MCP server, and
`evic mcp` serves what evic heard as Model Context Protocol tools.
[For agents and scripts](agents.md) is the whole contract, and the
[cheat sheet](cheatsheet.md) is evic on one page.

## Where next

- [The cookbook](cookbook.md): the same assertions from a shell, pytest,
  JavaScript and GitHub Actions.
- [Questions](faq.md), starting with why a test got `count: 0`.
- [evic and the alternatives](comparison.md): when a mock or a consumer
  in the test is the better choice.
