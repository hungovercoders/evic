---
name: event-design
description: Design or review the events a service publishes, with evic as the proving ground, names and types, what goes in the payload, the envelope, identifiers and time, ordering and duplicates, versioning and breaking changes, sensitive data and the AsyncAPI 3 document that describes them, each decision checked by `evic check`, `evic mock` or a question to `evic serve`. Use whenever the user is adding or changing an event, writing or reviewing an AsyncAPI document, choosing between a thin and a full payload, planning a change consumers will feel, or asks whether an event is well designed, even when they do not name evic.
---

# Designing events

Design the contract before the code, then prove the code against the
contract with evic. The `evic` skill beside this one covers the commands
and the questions, and `event-security` what must not be in an event and
who may send one; this one covers the decisions, each with the check
that holds it. [references/asyncapi.md](references/asyncapi.md) has a
contract skeleton evic reads and the review checklist;
[references/envelopes.md](references/envelopes.md) the CloudEvents and
EventBridge attributes and what each delivery guarantee asks of a
consumer.

## The loop

1. Write (or change) the AsyncAPI 3 document first: one message per
   event, named after the event's type, with a payload schema and an
   example.
2. `evic check --contracts ./asyncapi --json`: every problem in the
   documents, each with its file and line. Fix until `ok` is `true`.
3. `evic mock --contracts ./asyncapi --every 0`, then ask for an event
   with `POST /v1/mock`: the design is something a consumer can receive
   before a line of the publisher exists. `--to <url>` posts each one to
   the consumer under test.
4. Build the publisher, run it against `evic serve --contracts
   ./asyncapi`, and ask for what it published: `valid` must be `true`,
   not `null`, for every type the document has.
5. `evic check --contracts ./asyncapi -C . --strict` in CI, so a test
   that asks about a type or a field the contract lacks fails there and
   not by timing out. `--format github` shows each finding on the
   pull request, at its line.

Edit the document when an event reveals a gap, never only the publisher:
the document is the contract, and consumers read it, not the code.

## What an event is

An event states a fact that has happened, in the past tense, about one
thing: `PaymentSettled`, not `SettlePayment` (that is a command, and it
has one receiver who may refuse) and not `PaymentUpdated` (which says
nothing a consumer can act on without comparing).

- One type per fact. A `status` field that turns one type into five is
  five events sharing a name: consumers filter on the type, brokers
  route on it, and evic finds the contract by it.
- Publish what the service decided, not what a table row now holds. A
  consumer should not have to know your schema to learn that a payment
  was refunded.
- Name types in one casing and keep to it: `PaymentSettled`, or
  `payments.settled` where the type is a NATS subject, a Kafka topic or
  a RabbitMQ routing key (a message with no envelope has that for its
  type, and its contract message must be named the same).
- The publisher owns the event. Consumers may not ask for a field by
  editing the contract; they ask the owner, who decides for all of them.

## The payload

| Choice | Carries | Use when |
|---|---|---|
| Thin (a notification) | identifiers only: `paymentId` | the data is sensitive or large, and consumers can call back for it |
| Full (state carried) | the facts a consumer needs to act: `paymentId`, `amount`, `currency` | consumers should not depend on the publisher being up, or on reading state that has moved on |
| Delta | what changed, old and new | rarely: it is only right if no event is ever lost or reordered |

Default to full for the fields the fact is about and thin for the rest.
Whichever it is:

- Always carry the identifier of the thing the event is about, as its
  own field. It is what a test filters on (`where=data.paymentId:p-1`)
  and what a consumer deduplicates and orders by.
- Money is an amount and a currency, never a float alone; decide once
  whether the amount is a number or minor units, and say so in the
  schema. Times are RFC 3339 in UTC. Enumerations are closed lists in
  the schema, not free text.
- `required` is a promise: list only what every instance has. An absent
  optional field and a `null` are different things; allow one of them.
- Leave out what no consumer may see: card numbers, passwords, tokens,
  and personal data that is not the point of the event. An event is
  copied into every consumer's logs and dead-letter queues and cannot
  be taken back.

## The envelope

The envelope says what the event is and the payload says what happened;
keep them apart. Use CloudEvents 1.0 unless the bus has its own (Amazon
EventBridge does): `id`, `source`, `type` and `specversion` are required,
`time` is worth always sending, and the payload goes in `data`. evic
reads either, and the payload is under `data` and the name under `type`
in its answers whatever carried it.

- `id` is unique per event and stable across retries: the same fact
  sent twice has the same `id`, which is what lets a consumer drop the
  second.
- `source` names the publisher, not the machine: `payments-api`.
- `time` is when the fact happened, not when it was sent.
- Put a correlation identifier (the request or the saga that caused
  this) in an extension attribute, so a trace survives the bus.

## Delivery: assume the worst

Almost every bus delivers at least once and promises order only within
a partition or not at all. So design for it, and say it in the document:

- **Duplicates.** Consumers must be idempotent, keyed on `id` (or on
  the identifier plus the fact). Prove the publisher's half: the same
  action retried must not produce a second event with a new `id`.
- **Order.** If consumers need order, carry it: a per-entity `sequence`
  or `version` in the payload, so a late event is recognised and
  dropped. Do not rely on arrival order across types.
- **Loss.** Publish in the same transaction as the state change (an
  outbox), or the service will sooner or later commit one without the
  other. A test for it asks evic both ways: the event is there after
  success, and `absent=3s` holds after a failure that rolled back.

```sh
cursor=$(curl -s localhost:4010/v1/events | jq -r .cursor)
# make the payment fail
curl -s "localhost:4010/v1/events?since=$cursor&type=PaymentSettled&where=data.paymentId:p-1&absent=3s" | jq .absent.held
```

## Change and versions

Add optional fields and new event types freely: consumers ignore what
they do not know, so do not set `additionalProperties: false` on a
payload you mean to grow. These break consumers and need a new type:
removing or renaming a field, changing a type or a unit, making an
optional field required, narrowing an enumeration, changing what the
event means.

For a breaking change, publish a new type beside the old one
(`PaymentSettledV2`, or `payments.settled.v2`), each with its own
message in the document, and keep publishing both until every consumer
has moved and a date has passed. Do not put the version only inside the
payload: routing and contracts work on the type. `info.version` of the
document moves with every change, so a consumer can say which contract
it was built against.

## The AsyncAPI document

Write AsyncAPI 3.0: a channel per address, an operation with `action:
send` for what the service publishes, and under `components.messages`
one message per event whose key (or `name`) is exactly the event's
type. Each message gets a `summary`, a JSON Schema `payload` with
`required` and types, and an `examples` entry: `evic mock` publishes the
example, and `evic check` fails one that breaks its own schema. Share
schemas under `components.schemas` with `$ref`s, or in a file beside the
document: evic follows a `$ref` to a file in the same repository, and
not to a URL. Keep the document in the
repository beside the code, and treat a diff to it as the review.

## Before you call it done

Walk [the checklist](references/asyncapi.md#review-checklist): every
event a past-tense fact with one type, the identifier in the payload,
no secrets, an `id` stable across retries, duplicates and order
answered, every message with a schema and an example, `evic check
--strict` clean, the mock's payloads valid, and the real publisher's
events `valid: true` under `evic serve --contracts`.
