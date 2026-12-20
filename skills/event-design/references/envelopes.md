# Envelopes and delivery

What goes around the payload, and what each kind of delivery asks of
the publisher and the consumer.

## CloudEvents 1.0

| Attribute | Required | Holds |
|---|---|---|
| `specversion` | yes | `1.0` |
| `id` | yes | unique per event for its `source`; the same when the same fact is sent again |
| `source` | yes | who published it, as a URI reference: `payments-api`, `/services/payments` |
| `type` | yes | the event's name: `PaymentSettled` |
| `time` | no | when the fact happened, RFC 3339 |
| `subject` | no | the thing it is about, when routing needs it outside the payload |
| `datacontenttype` | no | `application/json` unless it is something else |
| `dataschema` | no | a URI for the payload's schema |
| `data` | no | the payload |

Extension attributes are lower-case letters and digits; use one for a
correlation identifier (`correlationid`) and, on Kafka, `partitionkey`.

Two ways to send one:

- **Structured**: the whole event is the JSON body, with
  `Content-Type: application/cloudevents+json`.
- **Binary**: the payload is the body and each attribute is a header:
  `ce-type` over HTTP and NATS, `ce_type` on Kafka,
  `cloudEvents:type` on RabbitMQ.

```sh
curl -X POST http://127.0.0.1:4010/v1/ingest \
  -H 'Content-Type: application/cloudevents+json' \
  -d '{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"payments-api","time":"2026-12-07T10:00:00Z","data":{"paymentId":"p-1"}}'
```

## Amazon EventBridge

EventBridge has its own envelope. evic reads `detail-type` as the
event's `type` and `detail` as its `data`.

| Field | Holds |
|---|---|
| `detail-type` | the event's name |
| `source` | who published it |
| `detail` | the payload |
| `id`, `time` | set by EventBridge when the event is put |

Because EventBridge sets `id` itself, a retried `PutEvents` gets a new
one: carry your own stable identifier inside `detail` for consumers to
deduplicate on. A CloudEvent placed in `detail` is unwrapped by evic,
and keeps its own `id`.

## No envelope

A bare message on NATS, Kafka, SNS or RabbitMQ has only its subject,
topic or routing key to say what it is, so that is its `type`, and it
has no `id`, `source` or `time` of its own. Prefer an envelope: without
an `id` a consumer cannot tell a duplicate from a second fact.

## What delivery asks of you

| The bus gives | The publisher must | The consumer must |
|---|---|---|
| At most once | accept that events are lost, or not use it for facts that matter | cope with gaps |
| At least once (the usual case) | keep `id` stable across retries | be idempotent, keyed on `id` |
| Order within a key or partition | pick the key that needs ordering (the entity's identifier) | not assume order across keys |
| No order | carry a `sequence` or `version` per entity | drop what is older than what it has |
| A dead-letter queue | keep payloads free of what must not be stored | watch it, and replay safely |

Exactly-once delivery across a network is a property of the publisher
and consumer together (a transactional outbox on one side, idempotent
handling on the other), not something a bus provides.

## Checks with evic

```sh
# The same action twice publishes one fact, not two
curl -s "http://127.0.0.1:4010/v1/events?since=$cursor&type=PaymentSettled&where=data.paymentId:p-1" | jq .count

# A failed action publishes nothing
curl -s "http://127.0.0.1:4010/v1/events?since=$cursor&type=PaymentSettled&where=data.paymentId:p-1&absent=3s" | jq .absent.held

# Every event of a run held to its contract
curl -s "http://127.0.0.1:4010/v1/events?since=$cursor" | jq '[.events[] | select(.valid != true) | {type, errors}]'
```
