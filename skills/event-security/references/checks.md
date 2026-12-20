# The checks, as commands

Each control in the skill with the command that proves the publisher's
side of it, then the checklist to review an event flow against. The
commands assume `evic serve --contracts ./asyncapi` on its default
address, on a test bus or with events delivered to `/v1/ingest`.

## The contract refuses a leak

```sh
evic check --contracts ./asyncapi --strict
```

Then deliver an event built to leak and ask for its verdict:

```sh
curl -s localhost:4010/v1/ingest -H 'Content-Type: application/cloudevents+json' \
  -d '{"specversion":"1.0","id":"leak-1","type":"CardCharged","source":"test","data":{"paymentId":"p-1","amount":10.5,"currency":"GBP","cvv":"123"}}'
curl -s 'localhost:4010/v1/events?type=CardCharged&where=id:leak-1' | jq '.events[0] | {valid, errors}'
```

`valid` is `false`, and `errors` names the field. Try one leak for each
forbidden field, and one that hides a long value in a field that is
allowed.

## The publisher does not leak

Run the real publisher against evic, do everything it does, and look
for what should not be there:

```sh
curl -s localhost:4010/v1/events | jq '[.events[] | select(.valid != true) | {id, type, valid}]'
curl -s localhost:4010/v1/events | jq -c '.events[].data' | grep -Ei 'password|secret|token|authorization|[0-9]{13,19}'
```

The first must be `[]` and the second must print nothing. Add the
field names and patterns that are sensitive in this system.

## Nothing is published when nothing should be

```sh
cursor=$(curl -s localhost:4010/v1/events | jq -r .cursor)
# an action that must be refused: a wrong password, a declined card
curl -s "localhost:4010/v1/events?since=$cursor&type=PaymentSettled&absent=3s" | jq .absent.held
```

`true` means none arrived in the window. A refused action that still
publishes its success event is an authorisation bug consumers will act
on.

## A retry does not publish twice

```sh
cursor=$(curl -s localhost:4010/v1/events | jq -r .cursor)
# perform the action, then send the same request again
curl -s "localhost:4010/v1/events?since=$cursor&type=PaymentRefunded&where=data.paymentId:p-1" | jq '{count, ids: [.events[].id] | unique | length}'
```

`count` of `1`, or the same `id` on each. Two events with two ids is a
replay the publisher performs on itself.

## The tests ask only what the contract has

```sh
evic check --contracts ./asyncapi -C . --strict
```

A test that asks about a type or a field the contract lacks passes for
ever when it asserts absence. In CI this is the check that a security
test is testing something.

## evic is where it should be

```sh
curl -s localhost:4010/v1/health | jq '{adapter, buffered}'
```

`adapter` says which bus evic is listening on. Check the bus, topic or
account it was started with is the test one, and that it was not
started with an `--addr` other machines can reach.

## Review checklist

Payload

- [ ] No password, key, token, session identifier or signing secret.
- [ ] No card number, security code or bank account number; the last
      four digits at most.
- [ ] No personal data beyond the identifier, unless it is the point of
      the event and every subscriber may hold it.
- [ ] No free text, stack trace, query or hostname.
- [ ] Forbidden fields are `false` in the schema, and a leaking event is
      `valid: false`.
- [ ] Every string has a `pattern`, `maxLength`, `format` or `enum`;
      every array a `maxItems`.
- [ ] Examples hold made-up data.

Access

- [ ] One identity per service; publish and subscribe granted apart.
- [ ] No wildcard resource, subject or routing key in a grant.
- [ ] Applications cannot create rules, subscriptions or bindings.
- [ ] TLS on every hop; no credential in a logged URL.

Delivery

- [ ] Webhooks verify a signature over the raw body, with a timestamp,
      and refuse a replayed `id`.
- [ ] Consumers validate against the contract before acting.
- [ ] Consumers are idempotent on `id` and on the business key.
- [ ] Stale events are refused by `sequence` or `version`.
- [ ] Retries are bounded; the dead-letter queue is encrypted,
      access-controlled, alarmed and validated on replay.
- [ ] No query, command, path or markup is built from a field
      untreated; logs carry `id` and type, not payloads.

evic

- [ ] It listens to a test bus with a test account's credentials.
- [ ] It listens on a loopback address.
- [ ] `evic check --strict` and the leak tests run in CI.
