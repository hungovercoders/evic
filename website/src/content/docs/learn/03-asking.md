---
title: "Lesson 3: Ask precise questions"
description: "Lesson 3: pick events by type and by any field of their payload with where, and use a cursor to ask only about what happened after a moment."
---
**Goal.** Ask evic for exactly the events you mean: by type, by any field,
and only those heard after a moment you choose.

## You will need

- `evic demo` running ([lesson 1](01-what-is-evic.md)), `curl` and `jq`

## Steps

### 1. By type

`type` is an exact match on what happened:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentRefunded' | jq -c '.events[0] | {id, data}'
```

```json
{"id":"demo-6","data":{"paymentId":"p-1000","reason":"the customer asked"}}
```

### 2. By any field, with where

`where=<path>:<value>` is an equality test on one field. A path starts
with `id`, `type`, `source`, `time` or `data`, and goes as deep into the
payload as you need. Repeat it, and every condition must hold:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?where=data.paymentId:p-1001&where=data.currency:EUR' | jq -c '.events[] | {id, type}'
```

```json
{"id":"demo-4","type":"PaymentRequested"}
{"id":"demo-5","type":"PaymentSettled"}
```

### 3. How values compare

A number matches as a number, however it is written:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.amount:12.50' | jq .count
```

```
1
```

The demo publishes one mistake on purpose: `p-1001` is settled with its
amount as the text `"42.00"`, not the number `42`. An unquoted value
matches either a number or a string of the same text; quote it to match
only the string:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?where=data.paymentId:p-1001&where=data.amount:%2242.00%22' | jq -c '.events[] | {id, amount: .data.amount}'
```

```json
{"id":"demo-5","amount":"42.00"}
```

`%22` is a double quote, encoded for the URL.

### 4. Mistakes are refused, not ignored

A typo in a parameter would otherwise match everything and make a test
pass for the wrong reason, so evic says so:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?wher=data.paymentId:p-1000'
```

```json
{"error":{"code":"unknown-param","param":"wher","message":"unknown parameter \"wher\": the parameters are type, where, since and absent"}}
```

So does a path that does not start where a path may:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?where=paymentId:p-1000'
```

```json
{"error":{"code":"bad-where","param":"where","message":"\"paymentId:p-1000\": unknown field \"paymentId\": a path starts with id, type, source, time or data"}}
```

### 5. Only what happened after a moment

Every answer carries a `cursor`: a mark at the end of what evic had
heard when it answered. Pass it back as `since` and you are asked only
about what came later. This is how a test separates what its own action
caused from everything before it.

<!-- learn -->
```sh
cursor=$(curl -s http://127.0.0.1:4010/v1/events | jq -r .cursor)
curl -s "http://127.0.0.1:4010/v1/events?since=$cursor" | jq .count
```

```
0
```

Nothing has been heard since the mark, a moment ago. Ask again in a few
seconds and the count has grown: only the demo's newer events are
counted, though evic still holds all the old ones.

### 6. The same question in a body

A value with a space or an `&` in it is awkward in a URL.
`POST /v1/events/search` takes the same question as JSON, with nothing to
encode:

<!-- learn -->
```sh
curl -s -X POST http://127.0.0.1:4010/v1/events/search -H 'Content-Type: application/json' \
  -d '{"type":"PaymentRefunded","where":["data.reason:the customer asked","data.paymentId:p-1000"]}' | jq .count
```

```
1
```

## Checkpoint

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentRequested&where=data.currency:EUR&where=data.paymentId:p-1001' | jq -r '.events[0].id'
```

```
demo-4
```

## Exercise

How many events does evic hold about payment `p-1000`, of any type?

<details>
<summary>Solution</summary>

```sh
curl -s 'http://127.0.0.1:4010/v1/events?where=data.paymentId:p-1000' | jq -c '[.events[].type]'
```

```json
["PaymentRequested","PaymentSettled","ReceiptEmailed","PaymentRefunded"]
```

Four. Leaving `type` out asks about every type at once, which is how you
read the whole story of one payment.

</details>

## Going further

- [The where syntax](../where.md): array elements, keys with dots in
  them, quoting and URL encoding
- [Cursors](../http-api.md#cursors), and why one is opaque
- evic keeps the latest 1000 events; `--buffer` changes that
