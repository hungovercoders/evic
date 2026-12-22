---
title: The HTTP API
description: "The contract between evic and whatever asks it questions: the routes, parameters, responses and errors under /v1."
---

This is the contract between evic and whatever asks it questions: an
`events.http` file run by apic, `curl`, a test in any language. evic never
imports apic and apic knows nothing of evic; this page is all they share.

Everything is under `/v1`. Within `/v1` a change may only add: a new
field in a response, a new parameter, a new error code for a request that
was already refused. A client must ignore fields it does not know.
Anything that would change what an existing request means, or remove
something, is `/v2`, served beside `/v1`. `internal/server/contract_test.go`
pins the examples on this page byte for byte, bar those of `/v1/mock`.

| Route | Does |
| --- | --- |
| `GET /v1/events` | The events heard, filtered by query parameters |
| `POST /v1/events/search` | The same query as a JSON body |
| `GET /v1/health` | Whether evic is listening yet |
| `POST /v1/ingest` | Deliver an event (the webhook adapter) |
| `GET /v1/mock`, `POST /v1/mock` | What `evic mock` can publish, and publish one now. Only under [`evic mock`](#mock) |

Every response is `application/json`.

## Events

```sh
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1'
```

```json
{
  "count": 1,
  "cursor": "kz3f8a1c2b.7",
  "events": [
    {
      "id": "e-1",
      "type": "PaymentSettled",
      "source": "payments-api",
      "time": "2026-12-07T10:00:00Z",
      "data": { "paymentId": "p-1", "amount": 10.5 },
      "valid": true,
      "errors": []
    }
  ]
}
```

| Field | Is |
| --- | --- |
| `count` | How many events matched: the length of `events` |
| `cursor` | Pass it as `since` to see only what is heard after this response |
| `events` | The matches, oldest first; always an array, `[]` when nothing matched |
| `events[].id` | The event's own id, or `evic-<n>` when its envelope had none |
| `events[].type` | What happened: a CloudEvent's `type`, an EventBridge event's `detail-type` |
| `events[].source` | Who said so |
| `events[].time` | RFC 3339, UTC: the event's own time, or when evic received it if it carries none |
| `events[].data` | The payload: a CloudEvent's `data`, an EventBridge event's `detail`; `null` when there is none |
| `events[].valid` | `true` or `false` against the event's contract; `null` when no contract covers its type (see [validation.md](validation.md)) |
| `events[].errors` | Why `valid` is `false`, as `{path, message}`; always an array. `path` is a `where` path into the event (`data.amount`); for a message that [describes the whole CloudEvent](validation.md#a-message-that-describes-the-whole-cloudevent) it may also be an attribute's name, or empty for the event as a whole |

With apic's selectors that reads `body.$.count`, `body.$.events[0].data.paymentId`
and `body.$.events[-1].valid`.

### One shape for both envelopes

Whatever carried the event, its payload is under `data` and its name under
`type`, so one filter works for them all:

| Envelope | `type` | `data` |
| --- | --- | --- |
| CloudEvent, structured (`specversion` in the JSON) | `type` | `data` |
| CloudEvent, binary (`ce-specversion` header; `ce_specversion` on Kafka, `cloudEvents:specversion` on RabbitMQ) | `ce-type` | the body |
| EventBridge (`detail-type` and `detail`) | `detail-type` | `detail` |
| A CloudEvent inside an EventBridge `detail` | the CloudEvent's `type` | the CloudEvent's `data` |
| An SNS message that is none of these | its topic's name | the body |
| A NATS message that is none of these | its subject | the body |
| A Kafka message that is none of these | its topic | the value |
| A RabbitMQ message that is none of these | its routing key, or its exchange when it has none | the body |
| A Cloudflare Queues message that is none of these | its queue's name | the body |

A CloudEvent carried in `detail` is unwrapped, and takes whatever it lacks
(`id`, `source`, `time`) from the EventBridge envelope around it.

An SNS, NATS, Kafka, RabbitMQ or Cloudflare Queues message with no
envelope has only its topic, subject, routing key or queue to go by, so
`source` is empty, `id` is one evic gives it and `time` is when it
arrived; a body that is not JSON is a JSON string under `data`.

### Parameters

| Parameter | Means |
| --- | --- |
| `type` | Only events of exactly this type. Once at most |
| `where` | `<path>:<value>`: only events where that field equals the value. Repeatable; every condition must hold |
| `since` | A `cursor` from an earlier response: only events heard after it. `start`, or empty, is every event evic holds. Once at most |
| `absent` | A window such as `3s`: watch for a match that long. See [Absent](#absent-nothing-should-turn-up). Once at most |

A parameter evic does not know is refused (`unknown-param`) rather than
ignored: a typo such as `wher=` would otherwise match everything and make
a test pass for the wrong reason.

evic keeps the latest 1000 events (`--buffer`); older ones are dropped and
no longer match anything.

## The `where` syntax

`where=<path>:<value>` is an equality test on one field of an event:
`where=data.paymentId:p-1`. It is repeatable, and every condition must
hold. Paths, how values compare, quoting and URL encoding are in
[where.md](where.md), which is part of this contract.

## Search: the same query in a body

```http
POST {{evicUrl}}/v1/events/search
Content-Type: application/json

{
  "type": "PaymentSettled",
  "where": ["data.customer.name:Jo Bloggs", "data.currency:GBP"],
  "since": "{{evicCursor}}",
  "absent": "3s"
}
```

Every field is optional and means what the parameter of the same name
does; `where` is an array of the same `<path>:<value>` strings. The
response is identical to `GET /v1/events`. A field evic does not know,
or a body that is not one JSON object, is `bad-body`.

A value holding a double quote or a backslash still has to be valid inside
a JSON string, which is JSON's rule rather than evic's.

## Absent: nothing should turn up

`absent=3s` turns the question round: watch for three seconds and report
whether a match was heard. The window is a duration (`500ms`, `3s`, `1m`),
above zero and at most `5m`.

evic answers **as soon as a match exists**, which includes an event it
already holds (after `since`, if given), and otherwise when the window
closes. The status is `200` either way: evic answered the question, and
the answer is in the body.

Nothing turned up:

```json
{
  "count": 0,
  "cursor": "kz3f8a1c2b.7",
  "events": [],
  "absent": { "window": "3s", "held": true }
}
```

Something did, and here it is:

```json
{
  "count": 1,
  "cursor": "kz3f8a1c2b.8",
  "events": [ { "id": "e-5", "type": "PaymentFailed", "…": "…" } ],
  "absent": { "window": "3s", "held": false }
}
```

`absent.window` is the window as evic read it, and `absent.held` is `true`
exactly when `count` is `0`. The `absent` object appears only on a request
that asked for a window.

If evic was not listening for part of what the request asks about, it
cannot say that nothing turned up, and answers `503` with the code `gap`
instead: see [Gaps](#gaps-when-evic-was-not-listening).

Give an absent request a timeout longer than its window (apic's default is
30 seconds), and do not put `# @retry` on it: a retry waits out the window
again.

## Gaps: when evic was not listening

Started with `--reconnect`, evic survives a lost connection to NATS,
Kafka or RabbitMQ ([Reconnecting](cli.md#reconnecting)). Without that
flag none of this section can happen: a lost connection ends evic.

On NATS and RabbitMQ, what was published while evic was away was not
heard. That stretch is a gap, and an answer whose question reaches back
over one says so:

```json
{
  "count": 0,
  "cursor": "kz3f8a1c2b.9",
  "events": [],
  "gaps": [ { "from": "2026-12-07T10:00:05Z", "to": "2026-12-07T10:00:08Z" } ]
}
```

| Field | Is |
| --- | --- |
| `gaps` | The stretches evic was not listening in, oldest first, that fall after the request's `since` (every one, with no `since`). Left out when there are none |
| `gaps[].from` | When evic noticed the connection had ended. RFC 3339, UTC |
| `gaps[].to` | When it was listening again. Left out while it is still reconnecting |

A gap is placed by cursor, not by clock: it covers a request whose
`since` was taken before evic was listening again. A cursor taken
afterwards is past it.

Events that match are still returned, with `gaps` beside them. What evic
will not do is vouch for silence across a gap. An `absent` request that
found no match and covers a gap, or is waiting when the connection
ends, is answered at once with:

```json
{
  "error": {
    "code": "gap",
    "message": "evic was not listening from 2026-12-07T10:00:05Z to 2026-12-07T10:00:08Z: it cannot say that nothing was published"
  }
}
```

and the status `503`, so a test that asserts `status == 200` fails
rather than passes on events evic never heard. Take a new cursor and
run the scenario again.

On Kafka there is no gap: evic reads on from the offsets it had reached.
Only while it is reconnecting is there one, still open, and it is
forgotten once evic has caught up.

## The six answers

Each outcome a test cares about is told apart by status and body:

| What happened | Status | Body | Assert with apic |
| --- | --- | --- | --- |
| Events matched | `200` | `count` ≥ 1, the events | `body.$.count >= 1` |
| Nothing matched (yet) | `200` | `{"count":0,"cursor":"…","events":[]}` | `body.$.count == 0`; with `# @retry`, polls until it is not |
| An absent window held | `200` | `count` 0, `absent.held` true | `body.$.count == 0`, `body.$.absent.held == true` |
| An absent window saw an event | `200` | `count` ≥ 1, the events, `absent.held` false | fails `body.$.count == 0`; the events are in the report |
| An absent window covers a gap | `503` | `{"error":{"code":"gap",…}}` | fails `status == 200`: evic cannot say |
| The request was wrong | `400` | `{"error":{…}}` | `status == 400`, `body.$.error.code == bad-where` |

## Errors

```json
{
  "error": {
    "code": "unknown-param",
    "param": "wher",
    "message": "unknown parameter \"wher\": the parameters are type, where, since and absent"
  }
}
```

`code` is for a program and does not change; `message` is for a person
and may be reworded; `param` names the parameter at fault and is left out
when there is none.

| Status | `code` | `param` | When |
| --- | --- | --- | --- |
| 400 | `bad-where` | `where` | A condition has no colon, an unknown first name, an empty key, a broken `[…]` or a broken quoted value; or the request carries more than 64 conditions |
| 400 | `bad-since` | `since` | The cursor is not one this evic run handed out. A cursor does not survive a restart: take a new one |
| 400 | `bad-absent` | `absent` | Not a duration, zero or less, or longer than `5m` |
| 400 | `bad-type` | `type` | `type` was given more than once (likewise `bad-since`, `bad-absent`) |
| 400 | `unknown-param` | the name | A query parameter evic does not have |
| 400 | `bad-query` | | The query string could not be decoded (`%zz`) |
| 400 | `bad-body` | | `POST /v1/events/search` or `POST /v1/mock` without one JSON object of known fields |
| 400 | `bad-event` | | `POST /v1/ingest` with something evic cannot read as an event (`413` when the body is over 1 MiB; `503` when evic is shutting down, or is behind on what it was already sent, with `Retry-After`) |
| 403 | `forbidden` | | The request came from a web page on another site, or asked evic for a name a web page could own: see [who may ask](#who-may-ask) |
| 404 | `not-found` | | No such route; `/events` without `/v1` is one |
| 405 | `method-not-allowed` | | The route exists and takes another method (named in `Allow`) |
| 400 | `bad-type` | `type` | `POST /v1/mock` with no `type`, or one no contract has a message for |
| 503 | `starting` | | `POST /v1/mock` before evic is listening |
| 500 | `failed` | | `POST /v1/mock` could not deliver the event to evic itself |
| 503 | `gap` | | An `absent` window found no match, and evic was not listening for part of what it covers. Only with `--reconnect` |

## Cursors

A cursor marks a point in what evic has heard. Capture one before the
action under test, and pass it as `since` afterwards, to ask only about
what that action caused:

```http
### Start watching
# @name events-watch
# @capture evicCursor = body.$.cursor
GET {{evicUrl}}/v1/events
```

The cursor in a response excludes everything heard up to that moment, not
only what the request matched. It is opaque: do not build one or do
arithmetic on it. The one value you may write yourself is `start`, which
excludes nothing, so a file can default its cursor variable to it.

## Health

```json
{ "status": "ok", "version": "0.1.0", "adapter": "webhook", "buffered": 3 }
```

`adapter` is `webhook`, or `eventbridge`, `sns`, `nats`, `kafka`,
`rabbitmq` or `cloudflare` when evic is listening on a bus (`evic serve
--bus`, `--sns`, `--nats`, `--kafka`, `--rabbitmq` or
`--cloudflare-queue`).

`200` with `"status": "ok"` once evic is listening for events; `503` with
`"status": "starting"` before that. Wait for `200` before running tests:
an event published before then may not be caught. `buffered` is how many
events evic holds.

Started with `--reconnect`, evic also answers `503` with
`"status": "reconnecting"` while a lost connection to the bus is being
made again; without the flag it stops instead.

## Ingest

When evic listens on a bus (`evic serve --bus`) there is no
`/v1/ingest`, and a request for it is `not-found`. Otherwise, the webhook
adapter is how events reach evic when there is no bus to listen on: the service under test, an EventBridge API destination or an
SNS HTTP subscription posts them.

```sh
curl -X POST http://127.0.0.1:4010/v1/ingest \
  -H 'Content-Type: application/cloudevents+json' \
  -d '{"specversion":"1.0","type":"PaymentSettled","source":"payments-api","data":{"paymentId":"p-1"}}'
```

The body is one event or a JSON array of them, in any of the envelopes
[above](#one-shape-for-both-envelopes), up to 1 MiB. The answer is `202`
with `{"accepted": 1}`; a body evic cannot read as an event is refused
whole with `400` and `bad-event`, so the sender finds out. An accepted
event is queryable a moment later, not at once: poll for it.

## Who may ask

evic has no authentication: whoever can reach its address can ask. It
listens on the loopback interface unless `--addr` says otherwise, which
keeps other machines out, and it refuses the two ways a web page in a
browser on the same machine could get in, with `403` and `forbidden`:

- **A page on another site.** A request a browser marks as cross-site
  (`Sec-Fetch-Site: cross-site`), or whose `Origin` is not this machine,
  is refused, so a page cannot plant an event with a blind `POST`.
- **A name a page could own.** evic answers only when the `Host` is one
  no public DNS serves, so a page whose own name is made to resolve to
  evic's address is refused. On a loopback address that is an IP
  address, `localhost`, or a name under `.localhost` or `.internal`
  (`host.docker.internal` is how a container reaches it). On any other
  address, where a container's port is often published to the loopback
  interface, it is also a name with no dot in it (a compose service) and
  one under `.local` or `.svc` (a cluster's service).

curl, apic and any other client that is not a browser send no `Origin`
or `Sec-Fetch-Site` and are not affected by the first; the second
applies to every client. An evic reached by another name answers to it
once the name is in `EVIC_ALLOWED_HOSTS`, a comma-separated list, which
also lets a page at that name call it.

## Mock

[`evic mock`](cli.md#evic-mock) publishes events made from AsyncAPI
contracts, and adds one route to ask it for them. Under any other
command `/v1/mock` is `not-found`.

`GET /v1/mock` lists what it can publish: each message of the contracts,
the payload it publishes first, and whether that payload holds to its
own contract.

```json
{
  "types": [
    {
      "type": "PaymentSettled",
      "data": { "paymentId": "p-1", "amount": 10.5, "currency": "GBP" },
      "valid": true,
      "errors": []
    }
  ]
}
```

`valid` is `false`, with `errors`, when the payload was built from a
schema it could not satisfy (`uniqueItems`, say): give that message an
example.

`POST /v1/mock` publishes one event now and answers with it:

```http
POST {{evicUrl}}/v1/mock
Content-Type: application/json

{ "type": "PaymentSettled", "data": { "paymentId": "p-9" } }
```

```json
{
  "event": {
    "id": "mock-1",
    "type": "PaymentSettled",
    "source": "evic-mock",
    "time": "2026-12-07T10:00:00Z",
    "data": { "paymentId": "p-9", "amount": 10.5, "currency": "GBP" },
    "valid": true,
    "errors": []
  }
}
```

| Field | Is |
| --- | --- |
| `type` (request) | The message to make an event from. Required |
| `data` (request) | An object laid over the example payload: an object inside it is merged key by key, anything else replaces what was there. Optional |
| `event` | The event as `/v1/events` will show it. It is delivered through `/v1/ingest`, so it is in `/v1/events` a moment later, not necessarily at once: poll as for any event |
| `event.valid` | The payload against its contract, after `data` was laid over it. A change that breaks the contract is published and marked `false`: that is how to mock a bad event |
| `to` | With `--to` only: `{"url": "…", "status": 202}` when the consumer answered, `{"url": "…", "error": "…"}` when it could not be reached |

A message with several examples gives them in turn, one for each event
of that type.

