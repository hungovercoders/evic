# Threats, by where they enter

What can go wrong with an event, who can make it happen, and what stops
it. Use it to check a design has an answer in every row that applies.

## The threats

| Threat | Who can do it | What stops it |
|---|---|---|
| Forged event: a message that claims to be `PaymentSettled` | Anyone who can publish to the topic, or reach an unsigned webhook | Publish rights per service and per topic; signatures on webhooks; consumers re-read state before irreversible acts |
| Eavesdropping: reading events not meant for you | Anyone who can subscribe, read a dead-letter queue, or read a subscriber's logs | Subscribe rights per topic with no wildcards; thin payloads; encrypted queues; logging identifiers only |
| Leak by design: sensitive data in the payload | The publisher, by accident | Forbidden fields in the contract, checked in CI; review of every change to the AsyncAPI document |
| Replay: a real event delivered again | Anyone who captured one, or the bus itself | Idempotency on `id` and business key; signed timestamps on webhooks; `sequence` to refuse the stale |
| Reordering: an old event applied after a new one | The bus, or an attacker who delays | A per-entity `sequence` or `version`; never arrival order |
| Poison message: an event the consumer cannot process | Anyone who can publish | Validation before processing; bounded retries; a dead-letter queue with an alarm |
| Flooding: more events than a consumer can take | Anyone who can publish | Quotas per publisher; bounded sizes in the schema; backpressure; consumers that shed load |
| Injection: a field used to build a query, command or page | Anyone who can publish | The same escaping and parameterising as for a request; closed enumerations and patterns in the schema |
| Rerouting: a new rule or subscription that copies events elsewhere | Anyone with rights to change routing | Routing changes are an administrator's permission, logged and reviewed |
| Credential theft: a broker password read in transit or from a log | Anyone on the network path, or with log access | TLS on every hop; short-lived credentials; no password in a URL |
| The forgotten tap: a debugging subscriber left on production | Whoever started it | Test tools on test buses only; an inventory of subscriptions, checked |

## What each bus gives you

| Bus | Who may publish and subscribe | In transit | To watch for |
|---|---|---|---|
| Amazon EventBridge | IAM: `events:PutEvents` on a named bus for publishers; rules and targets for routing; a resource policy for other accounts | TLS always | `events:PutRule` and `events:PutTargets` reroute events: administrators only. A rule with a pattern of everything is a tap |
| Amazon SNS | IAM and the topic's policy: `sns:Publish` and `sns:Subscribe` apart | TLS always; encryption at rest with a KMS key | A topic policy with `"Principal": "*"`; `sns:Subscribe` to an HTTP endpoint outside the account |
| Kafka | ACLs per principal on topics and consumer groups, with SASL or mutual TLS to say who the principal is | TLS listeners; `PLAIN` sends the password as it is, so only over TLS | Wildcard and prefixed ACLs; automatic topic creation; an unauthenticated listener left open |
| NATS | Publish and subscribe permissions per user on subjects; accounts to separate tenants | TLS, required rather than offered | `>` in a subscribe permission; a server that only offers TLS, which an attacker on the path can strip |
| RabbitMQ | Configure, write and read permissions per user per virtual host; topic permissions on routing keys | `amqps://` | The `guest` user; `configure` rights for applications, which let them declare bindings; `#` as a binding key |
| A webhook | Whatever the receiver checks | HTTPS | No signature, no timestamp, a secret shared between senders, a slow handler |

## A signed webhook, in outline

The sender computes `HMAC-SHA-256(secret, timestamp + "." + body)` and
sends it with the timestamp in headers. The receiver:

1. Reads the raw body, up to a size limit, before parsing anything.
2. Refuses a timestamp more than five minutes from its own clock.
3. Computes the same value over the same bytes and compares in constant
   time; refuses with `401` on any difference.
4. Refuses an `id` it has seen within the window.
5. Answers `2xx`, then validates the payload against its contract and
   processes it.

Test each refusal with a request of your own: no signature, a wrong
one, a right one over a changed body, an old timestamp, and the same
delivery twice.
