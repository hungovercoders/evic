---
name: event-security
description: Secure or review the events a service publishes and consumes, with evic as the proving ground, what must never be in a payload, who may publish and who may subscribe, authenticating a webhook and a signed delivery, replays and duplicates as an attack, poison messages and dead-letter queues, validating at the boundary, least privilege on the bus, credentials in transit, and keeping a test tool such as evic away from production. Use whenever the user is adding an event that carries personal, payment or credential data, exposing a webhook, granting a service access to a bus, topic or queue, handling events from another team or a third party, or asks whether an event flow is safe, even when they do not name evic.
---

# Securing events

An event is a message nobody can take back. It is copied to every
subscriber, into their logs, their retries and their dead-letter queues,
and it is still there after the row it describes is deleted. So secure
the event at the publisher, where it is one thing, rather than at each
consumer, where it is many. The `evic` skill beside this one covers the
commands and `event-design` the shape of an event; this one covers what
goes wrong on purpose. [references/checks.md](references/checks.md) has
each check as a command and the review checklist;
[references/threats.md](references/threats.md) the threats by where
they enter, and what each bus gives you to stop them.

## The loop

1. List what the event carries and who will receive it. Anything a
   receiver must not see comes out of the payload now, not later.
2. Say it in the AsyncAPI document: forbid the fields by name and bound
   the ones that stay, so the contract refuses a leak instead of
   describing one.
3. `evic check --contracts ./asyncapi --strict`, then `evic serve
   --contracts ./asyncapi` beside the publisher under test: every event
   must be `valid: true`, and an event built to leak must be `valid:
   false`.
4. Ask evic for the negative as well as the positive: after an action
   that must publish nothing (a failed login, a rejected payment), ask
   with `absent`.
5. Keep both in CI, against a test bus. evic is a test tool: it has no
   login and keeps every payload it hears in memory, so it never
   listens to production.

## What must never be in a payload

| Never | Because | Carry instead |
|---|---|---|
| Passwords, API keys, tokens, session identifiers, signing secrets | Every subscriber and every log becomes a credential store | Nothing: an event states a fact, it does not grant access |
| A card number, its security code, a bank account number | It puts every consumer in scope of the rules for card data, and a dead-letter queue is rarely encrypted like a vault | The payment's identifier, and the last four digits when a person must recognise the card |
| Personal data that is not the point of the event (an email in `OrderShipped`, a date of birth, an address) | It cannot be erased from a consumer's copy when the person asks | The person's identifier; a consumer with the right to it calls back, and that call can be refused and audited |
| Free text a person typed | It carries whatever they typed, including the above, and markup a consumer may render | A code from a closed list, or the text behind an identifier |
| Internal detail (stack traces, SQL, hostnames, file paths) | It is a map for an attacker who reads one subscriber's logs | An error code |

Prefer a thin event for sensitive facts: identifiers only, and the data
behind an API that checks who is asking. Then make the contract hold
the line. A JSON Schema property whose schema is `false` may not be
present, which forbids a field by name while leaving the payload free
to grow; a bounded field has nowhere to hide a larger value:

```yaml
payload:
  type: object
  required: [paymentId, amount, currency]
  properties:
    paymentId: { type: string, maxLength: 64 }
    amount: { type: number }
    currency: { type: string, pattern: "^[A-Z]{3}$" }
    cardLast4: { type: string, pattern: "^[0-9]{4}$" }
    cardNumber: false
    cvv: false
```

A `cardLast4` that is only `type: string` holds a whole card number as
happily as four digits. Give every string a `pattern`, a `maxLength`, a
`format` or an `enum`, and keep real data out of the examples: `evic
mock` publishes them. Prove it both ways, not only that good events
pass:

```sh
curl -s localhost:4010/v1/ingest -H 'Content-Type: application/cloudevents+json' \
  -d '{"specversion":"1.0","id":"leak-1","type":"CardCharged","source":"test","data":{"paymentId":"p-1","amount":10.5,"currency":"GBP","cardNumber":"4242424242424242"}}'
curl -s 'localhost:4010/v1/events?type=CardCharged' | jq '.events[] | {id, valid, errors}'
```

`valid` must be `false` for the leak. `valid: null` means no contract
covered the type, which is not a pass: an event nobody described is
one nobody reviewed.

## Who may publish, who may subscribe

A consumer believes what an event says, so whoever can publish can make
every consumer act. Treat publish and subscribe as two permissions, each
granted to a named service, for named topics.

- One identity per service, never a shared one. A publisher may publish
  its own event types and nothing else; a consumer may read the topics
  it uses and may not publish to them.
- No wildcards in a grant: not `*` as the resource, not `>` or `#` as
  the subject. A wildcard subscription is how one compromised service
  reads every event in the company.
- Whoever can change the routing can redirect the events. Creating
  rules, subscriptions, bindings and consumer groups is an
  administrator's permission, not an application's.
- A consumer must not trust `source` or `type` because they are in the
  message: anyone who can publish can write them. Trust comes from the
  bus's access control, or from a signature.
- Encrypt in transit on every hop (`tls://`, `amqps://`, TLS on Kafka
  listeners), and never put a broker password in a URL that is logged.
  evic warns when it is asked to send one unencrypted.

evic needs the same care: the permissions it asks for are listed with
each bus in its documentation, and they belong to a test account. On
EventBridge and SNS it creates a rule or subscription and a temporary
queue, which is exactly the routing permission an application in
production should not hold.

## Webhooks and signed deliveries

A webhook is a public URL that makes your service do something. Without
proof of the sender it is an unauthenticated command endpoint.

- Verify a signature over the exact bytes received, with a secret per
  sender, before parsing: an HMAC-SHA-256 in a header is the usual
  form. Compare in constant time. Reject, with `401`, anything unsigned
  or wrongly signed, and do not say which.
- Sign a timestamp with the body and refuse one more than a few minutes
  old, or a captured delivery can be replayed for ever.
- Keep the delivery's `id` for as long as the timestamp window and
  refuse one seen before.
- Answer quickly with `2xx` and work afterwards, bound the body's size
  before reading it, and accept one content type.
- Rotate the secret by accepting two for a while. Never accept "any
  valid signature from any tenant" for a URL that names one tenant.

evic's own `POST /v1/ingest` checks no signature, on purpose: it is the
test double for the far end, listening on this machine only. Use it to
see exactly what a publisher sends, and test the consumer's refusal
with requests of your own: one unsigned, one stale, one replayed.

## Replays, duplicates and order as attacks

At-least-once delivery means a duplicate is normal, so an attacker's
replay looks like one. Idempotency is therefore a security control:

- Deduplicate on the event's `id`, and make the effect idempotent on
  the business key as well (a refund for `paymentId` happens once).
- An `id` must be unguessable where knowing it grants anything, and
  stable across the publisher's retries. Prove the publisher's half:
  retry the action and ask evic how many events it heard.
- Carry a per-entity `sequence` or `version`, and refuse an event older
  than the state it would change, or a stale `AccountUnlocked` undoes a
  lock.
- An event is not an authorisation. A consumer about to move money or
  grant access on the strength of one re-reads the state from the
  owner.

```sh
cursor=$(curl -s localhost:4010/v1/events | jq -r .cursor)
# perform the action, then retry it
curl -s "localhost:4010/v1/events?since=$cursor&type=PaymentRefunded&where=data.paymentId:p-1" | jq '.count, [.events[].id]'
```

## Validate at the boundary, and survive what fails

Every consumer validates what it receives against the contract before
acting, the publisher's own events included: the schema is the input
validation of an event-driven service. Size limits, closed
enumerations, bounded strings and numbers are what stop an event from
becoming an injection or an exhaustion.

A message a consumer cannot process must not be retried for ever (it
blocks the partition, which is a denial of service anyone who can
publish can cause) and must not be dropped silently:

- Retry a bounded number of times with backoff, then move it to a
  dead-letter queue, and alarm on that queue's depth.
- A dead-letter queue holds the worst payloads the system has seen.
  Give it the same encryption, access control and retention as the
  topic, or stricter, and never replay from it without validating
  again.
- Never build a query, a command line, a file path or HTML from a
  field of an event without the treatment a request parameter gets.
- Log the event's `id` and type, not its payload.

`evic check` is the same idea turned on the contract: it refuses an
example that breaks its own schema, and with `-C . --strict` a test that
asks about a field the contract does not have.

## Keep the test tool out of production

evic answers anyone who can reach it and holds every payload it has
heard. So: a test bus and a test account, never the production one; the
default loopback address, never `--addr 0.0.0.0` on a shared network;
synthetic data in the events it hears; and in CI, a job whose
credentials can reach the test bus and nothing else. If a review finds
evic, or any tap like it, subscribed to a production topic, that is the
finding.

## Before you call it done

Walk [the checklist](references/checks.md#review-checklist): nothing in
a payload a subscriber may not see, the forbidden fields refused by the
contract and proved with a leaking event, every string bounded, one
identity per service with no wildcards, TLS on every hop, webhooks
signed with a timestamp and refused on replay, consumers idempotent and
ordered, a bounded retry and a guarded dead-letter queue, nothing built
from an event's field unescaped, and evic on a test bus only.
