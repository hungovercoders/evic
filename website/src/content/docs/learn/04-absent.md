---
title: "Lesson 4: Prove something did not happen"
description: "Lesson 4: use absent to watch for an event that should not be published, and read held in the answer."
---
**Goal.** Assert that an event was *not* published, without guessing how
long to wait.

## The problem

"No `PaymentFailed` was published" is the hard half of event testing. An
empty answer straight after an action proves nothing: the event may be a
moment away. Sleeping for a while and then asking is slow when nothing
is wrong and still a guess when something is.

## You will need

- `evic demo` running ([lesson 1](01-what-is-evic.md)), `curl` and `jq`

## Steps

### 1. Watch for something that never comes

`absent=<window>` turns the question round: evic watches for that long
and reports whether a match was heard. The demo never publishes a
`PaymentFailed`:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=2s' | jq -c .
```

```json
{"count":0,"cursor":"dnhc8ag28ebiqrsxmy.9","events":[],"absent":{"window":"2s","held":true}}
```

The request took two seconds, and `absent.held` is `true`: nothing
turned up in the window. That is the assertion.

### 2. Watch for something that does

evic answers as soon as a match exists, and that includes an event it
already holds:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&absent=2s' | jq -c '{count: (.count > 0), held: .absent.held}'
```

```json
{"count":true,"held":false}
```

This one came back at once, with `held` `false` and the offending events
in `events`, so a failing test can show what was published. The status
is `200` both times: evic answered the question, and the answer is in
the body.

### 3. Only what your action caused

On its own, `absent` counts everything evic holds, which is rarely what
a test means. Take a cursor first ([lesson 3](03-asking.md)), and the
window watches only what comes after it.

Payment `p-1000` was refunded once, long ago. Was it refunded *again*
from now on?

<!-- learn -->
```sh
cursor=$(curl -s http://127.0.0.1:4010/v1/events | jq -r .cursor)
curl -s "http://127.0.0.1:4010/v1/events?type=PaymentRefunded&where=data.paymentId:p-1000&since=$cursor&absent=2s" | jq -c .absent
```

```json
{"window":"2s","held":true}
```

Cursor, action, then an `absent` since the cursor: that is the pattern
for "this command did not cause that event".

### 4. The limits

A window is a duration such as `500ms`, `3s` or `1m`, above zero and at
most five minutes:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=1h' | jq -r .error.code
```

```
bad-absent
```

Pick the shortest window you trust. It is the price of every passing
run, and three seconds is a sensible start for a service on the same
machine.

## Checkpoint

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=1s' | jq .absent.held
```

```
true
```

## Exercise

Without a cursor, ask whether any `PaymentRefunded` event for `p-1000`
turns up in the next second. Before you run it: will `held` be `true` or
`false`, and how long will it take?

<details>
<summary>Solution</summary>

```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentRefunded&where=data.paymentId:p-1000&absent=1s' | jq -c .absent
```

```json
{"window":"1s","held":false}
```

`false`, and at once: with no `since`, the refund evic already holds is
a match. Step 3 asked the same question after a cursor and got `true`.

</details>

## Going further

- [Absent](../http-api.md#absent-nothing-should-turn-up) in the contract
- [Gaps](../http-api.md#gaps-when-evic-was-not-listening): when evic was
  reconnecting to a bus during a window it cannot say nothing happened,
  and refuses rather than guess
