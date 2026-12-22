# An AsyncAPI document evic reads

A skeleton to start from, then the checklist to review it against. The
document is AsyncAPI 3.0 with JSON Schema payloads (2020-12 or
draft-07), in a directory of `.yaml`, `.yml` or `.json` files passed as
`--contracts`.

## Skeleton

```yaml
asyncapi: 3.0.0
info:
  title: Payments events
  version: 1.2.0
  description: What the payments service publishes.
channels:
  payments:
    address: payments
    messages:
      PaymentSettled:
        $ref: "#/components/messages/PaymentSettled"
      PaymentFailed:
        $ref: "#/components/messages/PaymentFailed"
operations:
  publishPayments:
    action: send
    channel:
      $ref: "#/channels/payments"
components:
  messages:
    PaymentSettled:
      summary: A payment was settled.
      payload:
        $ref: "#/components/schemas/Payment"
      examples:
        - payload:
            paymentId: p-1a2b
            amount: 12.5
            currency: GBP
            settledAt: "2026-12-07T10:00:00Z"
    PaymentFailed:
      summary: A payment could not be taken.
      payload:
        type: object
        required: [paymentId, reason]
        properties:
          paymentId:
            $ref: "#/components/schemas/PaymentId"
          reason:
            type: string
            enum: [declined, expired, insufficient-funds]
      examples:
        - payload:
            paymentId: p-1a2b
            reason: declined
  schemas:
    PaymentId:
      type: string
      pattern: "^p-[0-9a-f]+$"
    Payment:
      type: object
      required: [paymentId, amount, currency]
      properties:
        paymentId:
          $ref: "#/components/schemas/PaymentId"
        amount:
          type: number
          exclusiveMinimum: 0
        currency:
          type: string
          minLength: 3
          maxLength: 3
        settledAt:
          type: string
          format: date-time
```

What evic takes from it:

- An event is checked against the message **named after its type**: the
  message's `name`, or failing that its key under `components.messages`
  or a channel's `messages`. A type with no such message gets `valid:
  null`, which is not a pass.
- A message with no envelope on NATS, Kafka, SNS or RabbitMQ has its
  subject, topic or routing key for a type, so name the message that
  (`name: payments.settled`).
- A message whose payload describes the whole CloudEvent (content type
  `application/cloudevents+json`, or a schema requiring `specversion`)
  may be named after what happened: it is found by the `type` its
  payload fixes with a `const`, and the event is held to it envelope
  and all.
- `$ref`s are followed inside the document and to a file beside it,
  within the repository the contracts are in. A `$ref` to a URL, or a
  `schemaFormat` that is not JSON Schema (Avro, say), stops evic.
- `evic mock` publishes a message's example when it has one, and builds
  a payload from the schema when it has none. It cannot build for
  `uniqueItems` or a condition, so a message with one needs an example.

## Proving it

```sh
evic check --contracts ./asyncapi --json | jq '{ok, findings}'
evic mock --contracts ./asyncapi --every 0 --addr 127.0.0.1:4010 &
curl -s http://127.0.0.1:4010/v1/mock | jq .                # each type, and whether its payload holds
curl -s -d '{"type":"PaymentSettled","data":{"paymentId":"p-9"}}' http://127.0.0.1:4010/v1/mock
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-9' | jq '.events[0].valid'
```

Then the real publisher, against `evic serve --contracts ./asyncapi`:
every event it sends must come back `valid: true`.

## Review checklist

Names and meaning

- [ ] Each event is a fact in the past tense about one thing
- [ ] One type per fact; no `status` field doing the work of a type
- [ ] One casing for types, and the message is named exactly the type

Payload

- [ ] The identifier of the thing is a field of its own
- [ ] `required` lists only what every instance has
- [ ] Money has an amount and a currency; times are RFC 3339 UTC
- [ ] Enumerations are listed in the schema
- [ ] No secrets, card data or personal data beyond the point of the event
- [ ] `additionalProperties` is not `false` on a payload that will grow

Envelope and delivery

- [ ] `id` is unique per fact and the same on a retry
- [ ] `source` names the service; `time` is when it happened
- [ ] The document or its descriptions say what consumers may assume about order and duplicates
- [ ] A sequence or version is carried where order matters
- [ ] The event is published with the state change, not after it

Change

- [ ] A breaking change is a new type beside the old, each with a message
- [ ] `info.version` moved with the change

The document

- [ ] Every message has a `summary`, a `payload` schema and an example
- [ ] `evic check --contracts ./asyncapi --strict` reports nothing
- [ ] `GET /v1/mock` shows every type with a payload that holds
- [ ] The publisher's real events are `valid: true` under `evic serve --contracts`
