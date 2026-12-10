---
title: "Lesson 5: Check events against their contracts"
description: "Lesson 5: give evic an AsyncAPI document with --contracts and read valid and errors on every event it hears."
---
**Goal.** Have evic check every event's payload against its AsyncAPI
contract, and read what it found.

## You will need

- evic installed ([lesson 1](01-what-is-evic.md)), `curl` and `jq`
- A free port, 4011. The demo can stay running on 4010.

## Steps

### 1. What the demo has been telling you

The demo has a contract built in, and one of its events breaks it on
purpose. You have seen the field already:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?where=id:demo-5' | jq -c '.events[0] | {type, valid, errors}'
```

```json
{"type":"PaymentSettled","valid":false,"errors":[{"path":"data.amount","message":"type: 42.00 has type \"string\", want \"number\""}]}
```

`valid` is `false`, and `errors` says where in the event and which rule.
Now do the same with a contract of your own.

### 2. Write a contract

[AsyncAPI](https://www.asyncapi.com/) describes the messages a service
publishes. evic reads version 3, and checks an event's `data` against the
payload schema of the message **named after the event's type**.

<!-- learn -->
```sh
mkdir -p asyncapi
cat > asyncapi/shop.yaml <<'YAML'
asyncapi: 3.0.0
info:
  title: Shop events
  version: 1.0.0
channels:
  orders:
    address: orders
    messages:
      OrderPlaced:
        $ref: '#/components/messages/OrderPlaced'
components:
  messages:
    OrderPlaced:
      payload:
        type: object
        required: [orderId, total]
        properties:
          orderId:
            type: string
          total:
            type: number
            minimum: 0
          currency:
            type: string
            enum: [GBP, EUR]
YAML
```

### 3. Start evic with it

In a second terminal:

<!-- learn:background http://127.0.0.1:4011/v1/health -->
```sh
evic serve --contracts ./asyncapi --addr 127.0.0.1:4011
```

```
evic dev listening on http://127.0.0.1:4011 (webhook adapter)
validating: OrderPlaced
```

The second line lists the types evic has a contract for.

### 4. Deliver three events

One that fits, one whose `total` is text, and one of a type the contract
does not mention:

<!-- learn -->
```sh
post() {
  curl -s -X POST http://127.0.0.1:4011/v1/ingest \
    -H 'Content-Type: application/cloudevents+json' -d "$1"
}
post '{"specversion":"1.0","id":"o-1","type":"OrderPlaced","source":"shop","data":{"orderId":"o-1","total":30,"currency":"GBP"}}'
post '{"specversion":"1.0","id":"o-2","type":"OrderPlaced","source":"shop","data":{"orderId":"o-2","total":"30"}}'
post '{"specversion":"1.0","id":"o-3","type":"OrderShipped","source":"shop","data":{"orderId":"o-1"}}'
```

```json
{"accepted":1}{"accepted":1}{"accepted":1}
```

All three are accepted. evic records what was published; it does not
stand in the way of it.

### 5. Read the verdicts

<!-- learn -->
```sh
curl -s http://127.0.0.1:4011/v1/events | jq -c '.events[] | {id, type, valid, errors}'
```

```json
{"id":"o-1","type":"OrderPlaced","valid":true,"errors":[]}
{"id":"o-2","type":"OrderPlaced","valid":false,"errors":[{"path":"data.total","message":"type: 30 has type \"string\", want \"number\""}]}
{"id":"o-3","type":"OrderShipped","valid":null,"errors":[]}
```

| `valid` | Means |
| --- | --- |
| `true` | The payload satisfies its message's schema |
| `false` | It does not, and `errors` says what broke |
| `null` | No message is named after this type, so nothing was checked |

`null` and not `true` for an unchecked event, so a test that asserts
`valid == true` cannot pass by accident. evic's own terminal marks each
line the same way: `valid`, `INVALID (…)`, or nothing.

## Checkpoint

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4011/v1/events?where=id:o-2' | jq -r '.events[0].errors[0].path'
```

```
data.total
```

## Exercise

Deliver an `OrderPlaced` with an `orderId` and no `total`. What does
`errors` say?

<details>
<summary>Solution</summary>

```sh
curl -s -X POST http://127.0.0.1:4011/v1/ingest -H 'Content-Type: application/cloudevents+json' \
  -d '{"specversion":"1.0","id":"o-4","type":"OrderPlaced","source":"shop","data":{"orderId":"o-4"}}'
curl -s 'http://127.0.0.1:4011/v1/events?where=id:o-4' | jq -c '.events[0].errors'
```

```json
[{"path":"data","message":"required: missing properties: [\"total\"]"}]
```

The path is `data` itself: the rule that failed belongs to the object,
not to a field that is not there.

</details>

Stop this evic with <kbd>Ctrl-C</kbd>. Keep the `asyncapi` directory:
[lesson 8](08-mock-and-agents.md) publishes events from it.

## Going further

- [Validation](../validation.md): how an event finds its message, and
  which schemas evic reads
- A contract evic cannot use stops it at start-up with
  [E102](../errors.md#e102) and the file's name, so a broken contract is
  never mistaken for "nothing to check"
