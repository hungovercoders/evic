---
title: Validating events against their contracts
description: "What valid and errors mean in a response, and which AsyncAPI documents evic reads."
---

What `valid` and `errors` in a response mean, and which AsyncAPI
documents evic can read. The fields themselves are part of the contract
in [http-api.md](http-api.md).

`evic serve --contracts <dir>` reads the AsyncAPI 3 documents in the
directory (`.yaml`, `.yml`, `.json`) and checks each event's `data`
against the payload schema of the message **named after the event's
type**: the message's `name`, or failing that its key under
`components.messages` or a channel's `messages`.

A NATS message with no envelope has its subject for a type, so the
message that covers it is the one named after the subject:
`payments.settled`, say, as its `name`. A Kafka message with no
envelope has its topic for a type in the same way, an SNS message its
topic's name, and a RabbitMQ message its routing key.

| `valid` | Means | `errors` |
| --- | --- | --- |
| `true` | The payload satisfies its message's schema | `[]` |
| `false` | It does not | What broke |
| `null` | No message is named after this type, the message has no payload, or evic was started without `--contracts` | `[]` |

`null` rather than `true` for an unchecked event, so `valid == true`
cannot pass by accident; assert `valid != false` to accept unchecked
events.

```json
"valid": false,
"errors": [
  { "path": "data.amount", "message": "type: ten has type \"string\", want \"number\"" }
]
```

`path` is where in the event, written as a `where` path with `[]` for "an
element of" (`data.lines[].sku`). `message` is the rule that failed, for a
person to read. The validator stops at the first failure, so there is one
entry today; treat `errors` as a list all the same.

Payload schemas are JSON Schema (2020-12 or draft-07). `$ref`s within the
document are followed; a `$ref` to another file, and a `schemaFormat`
that is not JSON Schema (Avro, say), stop evic at start-up with a message
naming them.

## Checking the contracts themselves

[`evic check --contracts dir`](cli.md#evic-check) reads the documents as
`serve` does without starting anything, and reports every problem where
`serve` stops at the first: a document it cannot use, an example that
breaks its own schema, a message with no payload. With `-C` it also
holds what a project's tests ask of evic against the contracts: a type
no message has, or a field no message declares.
