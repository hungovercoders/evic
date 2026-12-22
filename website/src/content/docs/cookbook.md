---
title: Cookbook
description: "Recipes for common jobs with evic: waiting until it listens, asserting an event was or was not published, from a shell, pytest, JavaScript, apic, GitHub Actions and a Cloudflare Worker."
---

Short answers to "how do I…". Each one stands alone. To try any of them
with nothing set up, start [`evic demo`](cli.md#evic-demo) in another
terminal: it publishes events for these to find.

## Wait until evic is listening

An event published before evic is ready may not be caught, so wait for
`/v1/health` to answer `200` before anything publishes:

```sh
evic serve --contracts ./asyncapi --quiet &
curl --retry 20 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:4010/v1/health
```

It answers `503` with `"status":"starting"` until the adapter is open,
which on an EventBridge bus takes a few seconds, and `200` with
`"status":"ok"` from then on.

## Assert that an action published an event

Mark where you are, act, then ask for what came after the mark:

```sh
evic=http://127.0.0.1:4010
cursor=$(curl -fsS "$evic/v1/events" | jq -r .cursor)

# ... the call that should publish PaymentSettled for p-1 ...

for attempt in $(seq 20); do
  found=$(curl -fsS "$evic/v1/events?since=$cursor&type=PaymentSettled&where=data.paymentId:p-1")
  [ "$(jq .count <<<"$found")" -gt 0 ] && break
  sleep 0.25
done
jq -e '.count == 1 and .events[0].valid == true' <<<"$found" > /dev/null
```

- Without `since` the question is about every event evic holds, an
  earlier test's included.
- An event arrives a moment after the call that caused it, so `count` of
  `0` straight away usually means "not yet": ask again for a few seconds.
- `valid` is `true` only when a contract covers the type and the payload
  fits it; `null` means nothing checked it. See [validation](validation.md).

## Assert that nothing was published

```sh
curl -fsS "$evic/v1/events?since=$cursor&type=PaymentFailed&where=data.paymentId:p-1&absent=3s" \
  | jq -e '.absent.held' > /dev/null
```

evic watches for three seconds and answers the moment a match turns up,
so a failure is reported at once and a pass takes the whole window. Do
not retry this request: a retry waits the window out again. More in
[Absent](http-api.md#absent-nothing-should-turn-up).

## Find the events that broke their contract

From a running `evic serve --contracts …`:

```sh
curl -fsS "$evic/v1/events" | jq '.events[] | select(.valid == false) | {id, type, errors}'
```

Or as they arrive, with nothing kept:

```sh
evic tail --contracts ./asyncapi | jq 'select(.valid == false)'
```

[`evic ui`](cli.md#evic-ui) shows the same with the `i` key.

## From pytest

evic needs no client library: the standard library's HTTP client is
enough.

```python
import json
import time
import urllib.parse
import urllib.request

EVIC = "http://127.0.0.1:4010"


def events(**params):
    query = urllib.parse.urlencode(params, doseq=True)
    with urllib.request.urlopen(f"{EVIC}/v1/events?{query}", timeout=30) as response:
        return json.load(response)


def published(since, type, where, wait=5.0):
    """The matching events, asking again until one arrives or wait runs out."""
    deadline = time.monotonic() + wait
    while True:
        found = events(since=since, type=type, where=where)
        if found["count"] or time.monotonic() > deadline:
            return found["events"]
        time.sleep(0.25)


def test_settling_a_payment_publishes_payment_settled():
    cursor = events()["cursor"]

    payment_id = settle_a_payment()  # your own call to the service under test

    [event] = published(cursor, "PaymentSettled", f"data.paymentId:{payment_id}")
    assert event["valid"] is True, event["errors"]

    failed = events(since=cursor, type="PaymentFailed", where=f"data.paymentId:{payment_id}", absent="3s")
    assert failed["absent"]["held"], failed["events"]
```

`where` may be a list, for several conditions: `where=["data.currency:GBP",
"data.amount:10.5"]`.

## From JavaScript

With Node's own test runner and `fetch`; the same helpers work under Jest
or Vitest.

```js
import assert from 'node:assert/strict';
import test from 'node:test';

const evic = 'http://127.0.0.1:4010';

async function events(params = {}) {
  const url = new URL('/v1/events', evic);
  for (const [name, value] of Object.entries(params)) url.searchParams.append(name, value);
  return (await fetch(url)).json();
}

// The matching events, asking again until one arrives or wait runs out.
async function published(params, wait = 5000) {
  const deadline = Date.now() + wait;
  for (;;) {
    const found = await events(params);
    if (found.count > 0 || Date.now() > deadline) return found.events;
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
}

test('settling a payment publishes PaymentSettled', async () => {
  const { cursor } = await events();

  const paymentId = await settleAPayment(); // your own call to the service under test

  const [event] = await published({ since: cursor, type: 'PaymentSettled', where: `data.paymentId:${paymentId}` });
  assert.equal(event?.valid, true);

  const failed = await events({ since: cursor, type: 'PaymentFailed', where: `data.paymentId:${paymentId}`, absent: '3s' });
  assert.equal(failed.absent.held, true);
});
```

## From apic

```sh
evic init --apic
```

writes `events.http` into an [apic](https://apic.sh/) project, with step
phrases, so a feature reads:

```gherkin
Scenario: Settling a payment publishes PaymentSettled
  Given I am watching for events
  When the payment is settled
  Then a PaymentSettled event is published for paymentId "{{paymentId}}"
  And no PaymentFailed event is published for paymentId "{{paymentId}}"
```

The polling and the window are in the file, as `# @retry` and
`absent=3s`, and it is yours to change. [The commands](cli.md#evic-init---apic)
has each phrase, and the
[payments example](https://github.com/hungovercoders/evic/tree/main/examples/payments)
is a whole project.

## In GitHub Actions

```yaml
- uses: hungovercoders/evic/setup-evic@v0
- run: |
    evic serve --contracts ./asyncapi --quiet &
    curl --retry 20 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:4010/v1/health
- run: npm test
```

`setup-evic` installs a release, checked against its published
checksums, and puts it on `PATH`; `with: version:` pins one. With
`--bus`, end the step that started evic with `kill %1; wait` so that it
is stopped with `SIGTERM` and removes its rule and queue.

To have the contracts, and what the tests ask of evic, checked before
anything runs, with each finding shown on the pull request:

```yaml
- run: evic check --contracts ./asyncapi -C . --strict --format github
```

Or as a code scanning upload, which needs `security-events: write`:

```yaml
- run: evic check --contracts ./asyncapi -C . --format sarif > evic.sarif
  continue-on-error: true
- uses: github/codeql-action/upload-sarif@v4
  with:
    sarif_file: evic.sarif
```

## In GitHub Actions, on an AWS role

evic reads AWS's static keys and nothing else, and a role assumed
through GitHub's OIDC provider arrives as exactly those: the
`aws-actions/configure-aws-credentials` action exports
`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` and
`AWS_REGION` to the steps after it. So no long-lived key is stored in
the repository, and evic needs nothing more:

```yaml
permissions:
  id-token: write   # lets the job ask GitHub for an OIDC token
  contents: read

steps:
  - uses: actions/checkout@v7
  - uses: aws-actions/configure-aws-credentials@v6
    with:
      role-to-assume: arn:aws:iam::123456789012:role/evic-ci
      aws-region: eu-west-2
  - uses: hungovercoders/evic/setup-evic@v0
  - run: |
      evic serve --bus payments --quiet &
      curl --retry 60 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:4010/v1/health
      npm test
      kill %1; wait
```

Give the role [the permissions evic needs](cli.md#listening-on-a-bus)
and no more. evic reads the credentials once, as it starts, and the
role's last an hour unless `role-duration-seconds` says otherwise: a
job that outlives them leaves evic unable to hear events or to remove
its rule and queue, so set it longer than the job.

## Deliver an event by hand

With no bus, anything can post to `/v1/ingest`. A structured CloudEvent:

```sh
curl -fsS http://127.0.0.1:4010/v1/ingest \
  -H 'Content-Type: application/cloudevents+json' \
  -d '{"specversion":"1.0","id":"e-1","type":"PaymentSettled","source":"payments-api","data":{"paymentId":"p-1","amount":10.5,"currency":"GBP"}}'
```

A binary one, with the envelope in headers and the payload as the body:

```sh
curl -fsS http://127.0.0.1:4010/v1/ingest \
  -H 'ce-specversion: 1.0' -H 'ce-id: e-2' -H 'ce-type: PaymentSettled' -H 'ce-source: payments-api' \
  -H 'Content-Type: application/json' \
  -d '{"paymentId":"p-2","amount":25,"currency":"GBP"}'
```

An array of events is taken in one request. See
[Ingest](http-api.md#ingest).

## Listen where the events already are

```sh
evic serve --bus payments                                     # Amazon EventBridge
evic serve --sns arn:aws:sns:eu-west-2:123456789012:orders    # Amazon SNS
evic serve --kafka localhost:9092 --topic payments            # Kafka
evic serve --nats nats://localhost:4222 --subject 'payments.>'  # NATS
evic serve --rabbitmq amqp://localhost --exchange payments    # RabbitMQ
evic serve --cloudflare-queue payments-evic                   # Cloudflare Queues
```

Whichever it is, the questions do not change: the tests above work
against any of them. On SNS, Kafka, NATS, RabbitMQ and Cloudflare Queues
a message that is not a CloudEvent takes its topic, subject, routing key
or queue as its `type`. [The commands](cli.md) has what each needs and
what it leaves behind (nothing). A Cloudflare Queue is the one evic
takes messages from: give it [a queue of its own](cli.md#listening-on-a-cloudflare-queue).

## Catch what a Cloudflare Queue carries

`evic serve --cloudflare-queue` pulls a queue itself, but only one that
is evic's to consume: see [Listening on a Cloudflare Queue](cli.md#listening-on-a-cloudflare-queue).
For a queue a Worker consumes, or one simulated by `wrangler dev`, the
consumer Worker can hand each batch to `/v1/ingest`. This one wraps every message as a CloudEvent,
taking the `type` from the message when it has one and the queue's name
when it does not:

```js
export default {
  async queue(batch, env) {
    const events = batch.messages.map((message) => ({
      specversion: "1.0",
      id: message.id,
      type: message.body.type ?? batch.queue,
      source: batch.queue,
      time: message.timestamp.toISOString(),
      data: message.body,
    }));
    const answer = await fetch(`${env.EVIC_URL}/v1/ingest`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(events),
    });
    if (!answer.ok) throw new Error(`evic answered ${answer.status}`);
  },
};
```

Throwing has the queue deliver the batch again, so nothing is lost while
evic is not there. In the Worker's Wrangler configuration, `EVIC_URL` is
a variable and the queue is one it consumes:

```json
{
  "vars": { "EVIC_URL": "http://127.0.0.1:4010" },
  "queues": { "consumers": [{ "queue": "payments", "max_batch_timeout": 1 }] }
}
```

Under `wrangler dev` the queue is simulated on your machine, so
`evic serve` beside it hears everything the Worker's producers send,
with no account and no network. A Worker that publishes without a queue
can post to `/v1/ingest` the same way from wherever it publishes.

A deployed Worker cannot reach a loopback address. To let one in, give
evic a name with Cloudflare Tunnel and start evic with that name in
`EVIC_ALLOWED_HOSTS`, as [Who may ask](http-api.md#who-may-ask) says.
evic has no authentication and the name is public, so put Cloudflare
Access in front of it and take the tunnel down afterwards.

## Ask about a nested field, or a value with spaces

```sh
curl -fsS -G "$evic/v1/events" \
  --data-urlencode 'where=data.customer.name:Jo Bloggs' \
  --data-urlencode 'where=data.lines[0].sku:A-1'
```

`-G` with `--data-urlencode` has curl do the encoding. Every `where`
must hold, `[0]` is an array's first element and `[-1]` its last, and
the value is everything after the first colon. [The where syntax](where.md) has the
rest; `POST /v1/events/search` takes the same query as a JSON body when
encoding gets in the way.

## Give an AI agent the events

```sh
evic init --agents                  # the Agent Skills and .mcp.json, into the project
claude mcp add evic -- evic mcp     # or the tools alone: events, health and mock
evic mcp --http 127.0.0.1:4020      # or over HTTP, for an agent elsewhere
```

See [For agents and scripts](agents.md).
