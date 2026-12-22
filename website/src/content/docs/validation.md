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
| `true` | The event satisfies its message's schema | `[]` |
| `false` | It does not | What broke |
| `null` | No message covers this type, the message has no payload, or evic was started without `--contracts` | `[]` |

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

## A message that describes the whole CloudEvent

A contract may give a message the schema of the whole CloudEvent, the
envelope's attributes and `data` together, and name the message after
what happened rather than after the event's type:

```yaml
beer_created_v1:
  contentType: application/cloudevents+json
  payload:
    allOf:
      - $ref: ../../tools/asyncapi/cloudevent.yaml#/CloudEvent
      - type: object
        required: [data]
        properties:
          type: { const: com.example.beer.created.v1 }
          data: { $ref: "#/components/schemas/Beer" }
```

A payload **describes a CloudEvent** when its schema requires
`specversion`, or when its message has the content type
`application/cloudevents+json` (its own `contentType`, or the document's
`defaultContentType`) and the schema declares `specversion` or fixes
`type`. The content type alone is not enough: it is as often written
beside a schema of the data, which is read as data.

Such a message is found by its name, as any message is, and also by the
CloudEvent `type` its payload **fixes**: a `type` property with a
`const`, or an `enum` of one value, at the top of the payload or in a
member of its `allOf`, through any `$ref`. So it may be named after
what happened.

Its events are held to the schema as the CloudEvents they came as:
`data` against the `data` property, and the other attributes against
the rest. `path` reads as it does everywhere: `data.abv` for something
in the data, the attribute's name (`traceparent`) for an attribute, and
an empty string for the event as a whole, which is where a required
attribute that is missing is reported.

| The event arrived as | Held to the schema |
| --- | --- |
| A structured CloudEvent, or one in an EventBridge `detail` | The CloudEvent as it was sent |
| A binary-mode CloudEvent | Its `ce-` attributes, each a string as a header is, its content type as `datacontenttype`, and its body as `data` |
| Anything else (a bare message, a plain EventBridge event) | Its payload, against the `data` property alone: there is no envelope to check |

Two things to know:

- A type that is some message's name is that message's, even when
  another message fixes it. `evic mock`, `evic check` and the start-up
  line list a message by the type it fixes, not by its name.
- A type that two messages fix is left unchecked (`null`), since nothing
  says which is meant; [`evic check`](cli.md#evic-check) reports it as
  `ambiguous-type`.

Before this reading (evic 0.1.2 and earlier), a message named after its
type had its whole payload held against the event's `data`, so a
payload that described a CloudEvent failed every event. Those events
now get the verdict they deserve.

## Which documents are read

Payload schemas are JSON Schema (2020-12 or draft-07). A `schemaFormat`
that is not JSON Schema (Avro, say) stops evic at start-up with a
message naming it.

A `$ref` is followed within its document (`#/components/schemas/Beer`)
and to another file, by a path relative to the file the `$ref` is in
(`../../tools/asyncapi/cloudevent.yaml#/CloudEvent`); what that file
refers to is read from where it is. A message may itself be a `$ref` to
another file. The file must be inside the git repository the contracts
directory is in, or inside the contracts directory itself when it is in
no repository: a contract is as often someone else's, and what it refers
to ends up in schemas, error messages and what `evic mock` publishes. A
`$ref` to a file outside that, to a URL, or to more than 64 files stops
evic at start-up, naming it. Where there is no repository (a container
image, say), point `--contracts` at a directory that holds everything
the documents refer to.

A contracts directory may hold other documents: an OpenAPI document, a
data contract, a file of fixtures. Any `.yaml`, `.yml` or `.json` file
that is not an AsyncAPI document is passed over without a word. A file
with one of those extensions that is not YAML or JSON at all stops evic,
since it cannot tell what it was meant to be.

## Checking the contracts themselves

[`evic check --contracts dir`](cli.md#evic-check) reads the documents as
`serve` does without starting anything, and reports every problem where
`serve` stops at the first: a document it cannot use, an example that
breaks its own schema, a message with no payload. With `-C` it also
holds what a project's tests ask of evic against the contracts: a type
no message has, or a field no message declares.
