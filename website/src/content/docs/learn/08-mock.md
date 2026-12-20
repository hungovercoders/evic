---
title: "Lesson 8: Mock a publisher"
description: "Lesson 8: publish the events a service will publish, made from its AsyncAPI contract with evic mock, before the service exists."
---
**Goal.** Publish the events a service *will* publish, before it exists,
and test what consumes them.

## You will need

- evic installed, `curl` and `jq`
- The `asyncapi` directory from [lesson 5](05-contracts.md). If you do
  not have it, step 2 of that lesson writes it.
- A free port, 4011

## Steps

### 1. Start a mock

The service that publishes `OrderPlaced` is not written yet, but its
contract is. `evic mock` is `evic serve` with a publisher made from that
contract. In a second terminal:

<!-- learn:background http://127.0.0.1:4011/v1/health -->
```sh
evic mock --contracts ./asyncapi --every 0 --addr 127.0.0.1:4011
```

```
evic dev listening on http://127.0.0.1:4011 (webhook adapter)
validating: OrderPlaced
mock: publishes when asked, made from the contracts. To ask for one:
  curl -d '{"type":"OrderPlaced"}' http://127.0.0.1:4011/v1/mock
```

`--every 0` publishes only when asked, which is what a test wants. Leave
it off and the mock publishes an event of each type every second and a
half, as `evic demo` does.

### 2. See what it can publish

<!-- learn -->
```sh
curl -s http://127.0.0.1:4011/v1/mock | jq -c '.types[]'
```

```json
{"type":"OrderPlaced","data":{"currency":"GBP","orderId":"string","total":0},"valid":true,"errors":[]}
```

The payload is built from the schema: the first of an `enum`, a
`minimum`, a placeholder for a plain string. A message that carries
`examples` in the contract has those used instead, in turn.

### 3. Ask for the event a test needs

`data` is laid over the payload, so you choose only the fields the test
will look for:

<!-- learn -->
```sh
curl -s -d '{"type":"OrderPlaced","data":{"orderId":"o-77"}}' http://127.0.0.1:4011/v1/mock | jq -c .event.data
```

```json
{"currency":"GBP","orderId":"o-77","total":0}
```

It is published to evic like any other event, so everything from the
earlier lessons works on it:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4011/v1/events?type=OrderPlaced&where=data.orderId:o-77' | jq -c '{count, valid: .events[0].valid}'
```

```json
{"count":1,"valid":true}
```

`--to <url>` posts each event to a consumer as well, which is how you
test the service that *handles* `OrderPlaced` before the one that
publishes it exists.

## Checkpoint

<!-- learn -->
```sh
curl -s -d '{"type":"OrderPlaced","data":{"total":"free"}}' http://127.0.0.1:4011/v1/mock | jq .event.valid
```

```
false
```

The mock publishes what you ask for, even when it breaks the contract,
and says so: that is how you test what a consumer does with a bad
event.

## Exercise

Ask the mock for a type its contract does not have. What does it answer,
and what does the answer tell you?

<details>
<summary>Solution</summary>

```sh
curl -s -d '{"type":"OrderShipped"}' http://127.0.0.1:4011/v1/mock
```

```json
{"error":{"code":"bad-type","param":"type","message":"no contract has a message named \"OrderShipped\": the types are OrderPlaced"}}
```

`400`, with the types it does have. The mock publishes only what a
contract describes, so a test written against it cannot drift from the
contract.

</details>

Stop the mock with <kbd>Ctrl-C</kbd>.

## Going further

- [`evic mock`](../cli.md#evic-mock), every flag, how a payload is built
  from a schema and how `examples` are used
- [The HTTP API](../http-api.md#mock), `GET` and `POST /v1/mock` in full
- [Lesson 9](09-agents.md) gives an AI agent the mock, and the rest of
  evic, as tools
