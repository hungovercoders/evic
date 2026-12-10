---
title: "Lesson 2: Catch your first event"
description: "Lesson 2: start evic serve, deliver CloudEvents and EventBridge events to it over HTTP, and read them back in one shape."
---
**Goal.** Run an evic of your own, deliver events to it, and see that a
CloudEvent and an EventBridge event come back in the same shape.

## You will need

- evic installed ([lesson 1](01-what-is-evic.md)), `curl` and `jq`
- A free port, 4011. The demo can stay running on 4010.

## Steps

### 1. Start evic

With no bus named, evic listens for events delivered to it over HTTP. In
a second terminal:

<!-- learn:background http://127.0.0.1:4011/v1/health -->
```sh
evic serve --addr 127.0.0.1:4011
```

```
evic dev listening on http://127.0.0.1:4011 (webhook adapter)
```

It holds nothing yet.

### 2. Deliver a CloudEvent

[CloudEvents](https://cloudevents.io/) is the envelope most buses and
services agree on. Its structured form is one JSON object:

<!-- learn -->
```sh
curl -s -X POST http://127.0.0.1:4011/v1/ingest \
  -H 'Content-Type: application/cloudevents+json' \
  -d '{"specversion":"1.0","id":"o-1","type":"OrderPlaced","source":"shop","data":{"orderId":"o-1","total":30}}'
```

```json
{"accepted":1}
```

evic's terminal logs it, and it can be asked for:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4011/v1/events?type=OrderPlaced' | jq -c '.events[]'
```

```json
{"id":"o-1","type":"OrderPlaced","source":"shop","time":"2026-12-10T20:35:03.756799613Z","data":{"orderId":"o-1","total":30},"valid":null,"errors":[]}
```

The event carried no `time`, so evic gave it the moment it arrived.
`valid` is `null` because this evic has no contracts to check against.

### 3. The same event, two other ways

A CloudEvent in binary mode has its envelope in `ce-` headers and its
payload as the whole body:

<!-- learn -->
```sh
curl -s -X POST http://127.0.0.1:4011/v1/ingest \
  -H 'Content-Type: application/json' \
  -H 'ce-specversion: 1.0' -H 'ce-id: o-2' -H 'ce-type: OrderPlaced' -H 'ce-source: shop' \
  -d '{"orderId":"o-2","total":12}'
```

An EventBridge event names the same things differently: `detail-type`
for the type and `detail` for the payload.

<!-- learn -->
```sh
curl -s -X POST http://127.0.0.1:4011/v1/ingest \
  -H 'Content-Type: application/json' \
  -d '{"id":"7f3c","detail-type":"OrderShipped","source":"shop","time":"2026-12-10T10:00:00Z","detail":{"orderId":"o-1"}}'
```

Ask for everything:

<!-- learn -->
```sh
curl -s http://127.0.0.1:4011/v1/events | jq -c '.events[] | {id, type, data}'
```

```json
{"id":"o-1","type":"OrderPlaced","data":{"orderId":"o-1","total":30}}
{"id":"o-2","type":"OrderPlaced","data":{"orderId":"o-2","total":12}}
{"id":"7f3c","type":"OrderShipped","data":{"orderId":"o-1"}}
```

Three envelopes in, one shape out. A test never has to know which bus or
which envelope an event travelled in.

### 4. What evic refuses

A body that is not an event is refused whole, so the sender finds out:

<!-- learn -->
```sh
curl -s -X POST http://127.0.0.1:4011/v1/ingest \
  -H 'Content-Type: application/json' -d '{"hello":"world"}'
```

```json
{"error":{"code":"bad-event","message":"event 0: not a CloudEvent (no specversion) or an EventBridge event (no detail-type and detail)"}}
```

Every error evic answers with has this shape: a `code` to branch on and a
`message` to read.

## Checkpoint

<!-- learn -->
```sh
curl -s http://127.0.0.1:4011/v1/events | jq .count
```

```
3
```

## Exercise

`/v1/ingest` takes a JSON array as well as one event. Deliver two
`OrderPlaced` events, `o-3` and `o-4`, in one request, and check the
count is now 5.

<details>
<summary>Solution</summary>

```sh
curl -s -X POST http://127.0.0.1:4011/v1/ingest -H 'Content-Type: application/json' \
  -d '[{"specversion":"1.0","id":"o-3","type":"OrderPlaced","source":"shop","data":{"orderId":"o-3"}},
       {"specversion":"1.0","id":"o-4","type":"OrderPlaced","source":"shop","data":{"orderId":"o-4"}}]'
curl -s http://127.0.0.1:4011/v1/events | jq .count
```

```
{"accepted":2}
5
```

</details>

Stop this evic with <kbd>Ctrl-C</kbd> when you are done; the next
lessons go back to the demo.

## Going further

- `evic tail` is `serve` without the questions: it prints each event as a
  line of JSON as it arrives, for piping into `jq` or a file. See
  [`evic tail`](../cli.md#evic-tail).
- `evic ui` is `serve` with a full-screen view of the events. See
  [`evic ui`](../cli.md#evic-ui).
- [One shape for both envelopes](../http-api.md#one-shape-for-both-envelopes)
  has exactly how each field is read.
