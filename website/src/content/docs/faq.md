---
title: FAQ
description: "Common questions about evic: what it is for, what it keeps, how it relates to apic and to your broker, and what it does not do."
---

## What is evic for?

Saying "this command caused that event" in a test. A service that
publishes events is hard to test from the outside: the event goes to a
bus, and the test has no way to ask the bus what it carried. evic
listens where the events are, keeps what it hears, and answers over
HTTP, so the test asks evic.

It is for tests, demos and looking at what a system publishes while you
work on it. It is not a broker, a monitoring system or an event store.

## Do I need apic?

No. evic's interface is [an HTTP API](http-api.md), and anything that can
make a request can ask it: `curl`, pytest, Jest, a Postman collection, an
AI agent. [apic](https://apic.sh/) is the client it has a ready-made
integration for (`evic init --apic` writes the requests and Gherkin
phrases), and neither tool knows the other exists.

## Does it replace my broker, or sit in front of it?

Neither. evic is one more listener. On EventBridge it adds a rule and a
queue of its own; on SNS it subscribes a queue of its own to the
topic; on Kafka it reads topics without joining a consumer
group; on NATS it subscribes; on RabbitMQ it binds a queue of its own to
your exchanges. Your services and their consumers see no difference,
and no message is taken from them.

A Cloudflare Queue is the exception. A queue hands each message to one
consumer, so evic pulling it takes what it hears: point
`--cloudflare-queue` at a queue of evic's own, never at one a service
depends on. evic refuses a queue that a Worker consumes.

## What does it leave behind?

Nothing. The EventBridge rule and queue, and the SNS subscription and
queue, are removed when evic stops,
the RabbitMQ queue goes with the connection, and Kafka, NATS and
Cloudflare Queues never had anything created on them. Stop evic with Ctrl-C or `SIGTERM` and not
`SIGKILL`, so that it can clean up; if it was killed on an EventBridge
bus or an SNS topic, look for a rule, a queue and a subscription named
`evic-…`.

## Where are the events kept?

In memory, in the evic process: the latest 1000, or `--buffer`. Nothing
is written to disk, and everything is gone when evic stops. That is
deliberate: a test run starts from nothing.

## Why did my test get `count: 0`?

Usually because the event had not arrived yet: it is published a moment
after the call that caused it, and reaches evic a moment after that. Ask
again for a few seconds before concluding nothing was published; the
[cookbook](cookbook.md#assert-that-an-action-published-an-event) has the
loop. The other causes, in the order worth checking:

- evic was not listening yet when the event was published. Wait for
  `/v1/health` to answer `200` first.
- The `since` cursor was taken after the action, not before.
- The `type` is not what you think. On SNS, Kafka, NATS and RabbitMQ a
  message that is not a CloudEvent is named after its topic, subject or
  routing key. Ask without `type` and look.
- A `where` path is missing its `data.` prefix. evic refuses that with
  `bad-where`, so check the status too.

## Why is `valid` `null`?

No contract covers that event's type: either evic was started without
`--contracts`, or no AsyncAPI message is named after the type or fixes
it as a CloudEvent's `type`. `null` is
"nobody checked", which is not a pass. See [validation](validation.md).

## Can it check that events arrive in order, or exactly once?

Not directly. `events` come back in the order evic heard them, and
`count` says how many matched, so a test can assert both. But evic sees
what its own subscription was delivered, which on most buses is "at
least once, in roughly this order", not a guarantee about what your
consumers saw.

## Can I use it in production?

It is not built for that. It keeps a bounded number of events in memory,
has no authentication on its HTTP API, and listens on `127.0.0.1` unless
told otherwise. Point it at a development or test environment. If you
bind it to another address, anyone who can reach that address can read
every event it holds.

## Does it reconnect when the broker goes away?

Not unless you ask. On NATS, Kafka and RabbitMQ a lost connection stops
evic with [E203](errors.md#e203). Events published while it was away
would be missing, and a test that then passed "no failure event was
published" would be wrong without a word; stopping loudly is the safer
failure.

`--reconnect 30s` keeps it running for a bus that comes back in that
time. On Kafka it reads on from where it stopped and misses nothing. On
NATS and RabbitMQ what was published meanwhile is gone, so evic records
the gap, reports it in the answers that reach back over it, and refuses
to say "nothing was published" across it. See
[Reconnecting](cli.md#reconnecting).

## Which buses, and which is next?

Amazon EventBridge, Amazon SNS, Kafka, NATS, RabbitMQ and Cloudflare
Queues, and deliveries over HTTP for everything else: an EventBridge API
destination or the service under test can post to `/v1/ingest`. There is
no client SDK for any of them in the binary; each protocol is spoken
directly. Ask for another in
[an issue](https://github.com/hungovercoders/evic/issues).

## What does it not read?

Avro and Protobuf payloads (no schema registry), zstd-compressed Kafka
batches, NATS JetStream streams, RabbitMQ streams and AMQP 1.0, and
the body of a Cloudflare Queues message sent as `v8`. AWS
credentials are static keys only. Each adapter's section in
[the commands](cli.md) lists its own limits.

## Is it free?

Yes. evic is open source under the
[MIT licence](https://github.com/hungovercoders/evic/blob/main/LICENSE).
It sends nothing anywhere: no telemetry, no update check. It is
provided as is, without warranty of any kind, and the authors are not
liable for any damages arising from its use: see the licence for the
full terms.
