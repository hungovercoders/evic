# The HTTP API

This is the contract between evic and whatever asks it questions: an
`events.http` file run by apic, `curl`, a test in any language. evic never
imports apic and apic knows nothing of evic; this page is all they share.

Everything is under `/v1`. Within `/v1` a change may only add: a new
field in a response, a new parameter, a new error code for a request that
was already refused. A client must ignore fields it does not know.
Anything that would change what an existing request means, or remove
something, is `/v2`, served beside `/v1`. `internal/server/contract_test.go`
pins every example on this page byte for byte.

| Route | Does |
| --- | --- |
| `GET /v1/events` | The events heard, filtered by query parameters |
| `POST /v1/events/search` | The same query as a JSON body |
| `GET /v1/health` | Whether evic is listening yet |
| `POST /v1/ingest` | Deliver an event (the webhook adapter) |

Every response is `application/json`.

## Events

```sh
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1'
```

```json
{
  "count": 1,
  "cursor": "kz3f8a1c2b.7",
  "events": [
    {
      "id": "e-1",
      "type": "PaymentSettled",
      "source": "payments-api",
      "time": "2026-12-07T10:00:00Z",
      "data": { "paymentId": "p-1", "amount": 10.5 },
      "valid": true,
      "errors": []
    }
  ]
}
```

| Field | Is |
| --- | --- |
| `count` | How many events matched: the length of `events` |
| `cursor` | Pass it as `since` to see only what is heard after this response |
| `events` | The matches, oldest first; always an array, `[]` when nothing matched |
| `events[].id` | The event's own id, or `evic-<n>` when its envelope had none |
| `events[].type` | What happened: a CloudEvent's `type`, an EventBridge event's `detail-type` |
| `events[].source` | Who said so |
| `events[].time` | RFC 3339, UTC: the event's own time, or when evic received it if it carries none |
| `events[].data` | The payload: a CloudEvent's `data`, an EventBridge event's `detail`; `null` when there is none |
| `events[].valid` | `true` or `false` against the event's contract; `null` when no contract covers its type (see [Validation](#validation)) |
| `events[].errors` | Why `valid` is `false`, as `{path, message}`; always an array |

With apic's selectors that reads `body.$.count`, `body.$.events[0].data.paymentId`
and `body.$.events[-1].valid`.

### One shape for both envelopes

Whatever carried the event, its payload is under `data` and its name under
`type`, so one filter works for both:

| Envelope | `type` | `data` |
| --- | --- | --- |
| CloudEvent, structured (`specversion` in the JSON) | `type` | `data` |
| CloudEvent, binary (`ce-specversion` header) | `ce-type` | the body |
| EventBridge (`detail-type` and `detail`) | `detail-type` | `detail` |
| A CloudEvent inside an EventBridge `detail` | the CloudEvent's `type` | the CloudEvent's `data` |

A CloudEvent carried in `detail` is unwrapped, and takes whatever it lacks
(`id`, `source`, `time`) from the EventBridge envelope around it.

### Parameters

| Parameter | Means |
| --- | --- |
| `type` | Only events of exactly this type. Once at most |
| `where` | `<path>:<value>`: only events where that field equals the value. Repeatable; every condition must hold |
| `since` | A `cursor` from an earlier response: only events heard after it. `start`, or empty, is every event evic holds. Once at most |
| `absent` | A window such as `3s`: watch for a match that long. See [Absent](#absent-nothing-should-turn-up). Once at most |

A parameter evic does not know is refused (`unknown-param`) rather than
ignored: a typo such as `wher=` would otherwise match everything and make
a test pass for the wrong reason.

evic keeps the latest 1000 events (`--buffer`); older ones are dropped and
no longer match anything.

## The `where` syntax

```text
where=<path>:<value>
```

The path ends at the first colon outside brackets. Everything after it is
the value, further colons included, so a timestamp or an ARN needs no
escaping:

```text
where=data.settledAt:2026-12-07T10:00:00Z
where=data.rule:arn:aws:events:eu-west-2:123456789012:rule/settled
```

### Paths

A path starts with one of five names:

| Path | Is |
| --- | --- |
| `id`, `type`, `source`, `time` | The event's own fields, as the response shows them |
| `data` | The payload, with a path into it |
| `detail` | Another name for `data`, for those who think in EventBridge |

Beneath `data` the path is the subset of JSONPath that names one value,
written as apic writes a body path:

| Path | Selects |
| --- | --- |
| `data.customer.address.city` | A key, at any depth |
| `data.items[0].sku`, `data.items[-1].sku` | An array element, from the start or the end |
| `data["key.with.dots"]`, `data["a:b"]` | A key that holds a dot, a bracket or a colon |

Any other first name is `bad-where`: `where=paymentId:p-1` is a mistake
for `where=data.paymentId:p-1`, and says so.

### Values

A condition is an equality test against one scalar.

| The field is | It matches when |
| --- | --- |
| a string | the value is the same text, case included |
| a number | the value is the same number: `10.5`, `10.50` and `1.05e1` all match `10.5` |
| `true` or `false` | the value is `true` or `false` |
| `null` | the value is `null` |
| an object or an array | never |
| not there | never: a missing field is not `null` |

So `where=data.ref:42` matches both the number `42` and the string `"42"`.
To match only the string, quote the value: `where=data.ref:"42"`. A quoted
value is a JSON string, so `\"` and `\\` work inside it, and it never
matches a number, a boolean or `null`. An empty value (`where=data.note:`)
matches the empty string.

Several conditions are ANDed, with each other and with `type`:

```text
/v1/events?type=PaymentSettled&where=data.paymentId:p-1&where=data.currency:GBP
```

There is no OR and no operator but equality. If later versions add
`contains` or a pattern, they will arrive as new parameters: what
`where` means will not change.

### URL encoding

The query string is decoded once, as any query string is, before `where`
is read. `%20` and `+` are both a space; a literal `&`, `#`, `+` or `%` in
a value must be percent-encoded (`%26`, `%23`, `%2B`, `%25`). A colon may
be encoded or not.

```text
where=data.customer.name:Jo%20Bloggs
where=data.customer.name:Jo+Bloggs
```

**apic substitutes `{{variables}}` into a URL as they are**, without
encoding them. An id passes through untouched, but a value with a space in
it produces a request line the HTTP server refuses before evic sees it
(`400 Bad Request`, with no JSON body). For a value that comes from a
variable and may hold anything, use the body form below, which has no
encoding to get wrong.

## Search: the same query in a body

```http
POST {{evicUrl}}/v1/events/search
Content-Type: application/json

{
  "type": "PaymentSettled",
  "where": ["data.customer.name:Jo Bloggs", "data.currency:GBP"],
  "since": "{{evicCursor}}",
  "absent": "3s"
}
```

Every field is optional and means what the parameter of the same name
does; `where` is an array of the same `<path>:<value>` strings. The
response is identical to `GET /v1/events`. A field evic does not know,
or a body that is not one JSON object, is `bad-body`.

A value holding a double quote or a backslash still has to be valid inside
a JSON string, which is JSON's rule rather than evic's.

## Absent: nothing should turn up

`absent=3s` turns the question round: watch for three seconds and report
whether a match was heard. The window is a duration (`500ms`, `3s`, `1m`),
above zero and at most `5m`.

evic answers **as soon as a match exists**, which includes an event it
already holds (after `since`, if given), and otherwise when the window
closes. The status is `200` either way: evic answered the question, and
the answer is in the body.

Nothing turned up:

```json
{
  "count": 0,
  "cursor": "kz3f8a1c2b.7",
  "events": [],
  "absent": { "window": "3s", "held": true }
}
```

Something did, and here it is:

```json
{
  "count": 1,
  "cursor": "kz3f8a1c2b.8",
  "events": [ { "id": "e-5", "type": "PaymentFailed", "…": "…" } ],
  "absent": { "window": "3s", "held": false }
}
```

`absent.window` is the window as evic read it, and `absent.held` is `true`
exactly when `count` is `0`. The `absent` object appears only on a request
that asked for a window.

Give an absent request a timeout longer than its window (apic's default is
30 seconds), and do not put `# @retry` on it: a retry waits out the window
again.

## The five answers

Each outcome a test cares about is told apart by status and body:

| What happened | Status | Body | Assert with apic |
| --- | --- | --- | --- |
| Events matched | `200` | `count` ≥ 1, the events | `body.$.count >= 1` |
| Nothing matched (yet) | `200` | `{"count":0,"cursor":"…","events":[]}` | `body.$.count == 0`; with `# @retry`, polls until it is not |
| An absent window held | `200` | `count` 0, `absent.held` true | `body.$.count == 0`, `body.$.absent.held == true` |
| An absent window saw an event | `200` | `count` ≥ 1, the events, `absent.held` false | fails `body.$.count == 0`; the events are in the report |
| The request was wrong | `400` | `{"error":{…}}` | `status == 400`, `body.$.error.code == bad-where` |

## Errors

```json
{
  "error": {
    "code": "unknown-param",
    "param": "wher",
    "message": "unknown parameter \"wher\": the parameters are type, where, since and absent"
  }
}
```

`code` is for a program and does not change; `message` is for a person
and may be reworded; `param` names the parameter at fault and is left out
when there is none.

| Status | `code` | `param` | When |
| --- | --- | --- | --- |
| 400 | `bad-where` | `where` | A condition has no colon, an unknown first name, an empty key, a broken `[…]` or a broken quoted value |
| 400 | `bad-since` | `since` | The cursor is not one this evic run handed out. A cursor does not survive a restart: take a new one |
| 400 | `bad-absent` | `absent` | Not a duration, zero or less, or longer than `5m` |
| 400 | `bad-type` | `type` | `type` was given more than once (likewise `bad-since`, `bad-absent`) |
| 400 | `unknown-param` | the name | A query parameter evic does not have |
| 400 | `bad-query` | | The query string could not be decoded (`%zz`) |
| 400 | `bad-body` | | `POST /v1/events/search` without one JSON object of known fields |
| 400 | `bad-event` | | `POST /v1/ingest` with something evic cannot read as an event (`413` when the body is over 1 MiB) |
| 404 | `not-found` | | No such route; `/events` without `/v1` is one |
| 405 | `method-not-allowed` | | The route exists and takes another method (named in `Allow`) |

## Cursors

A cursor marks a point in what evic has heard. Capture one before the
action under test, and pass it as `since` afterwards, to ask only about
what that action caused:

```http
### Start watching
# @name events-watch
# @capture evicCursor = body.$.cursor
GET {{evicUrl}}/v1/events
```

The cursor in a response excludes everything heard up to that moment, not
only what the request matched. It is opaque: do not build one or do
arithmetic on it. The one value you may write yourself is `start`, which
excludes nothing, so a file can default its cursor variable to it.

## Validation

`evic serve --contracts <dir>` reads the AsyncAPI 3 documents in the
directory (`.yaml`, `.yml`, `.json`) and checks each event's `data`
against the payload schema of the message **named after the event's
type**: the message's `name`, or failing that its key under
`components.messages` or a channel's `messages`.

| `valid` | Means | `errors` |
| --- | --- | --- |
| `true` | The payload satisfies its message's schema | `[]` |
| `false` | It does not | What broke |
| `null` | No message is named after this type, the message has no payload, or evic was started without `--contracts` | `[]` |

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

Payload schemas are JSON Schema (2020-12 or draft-07). `$ref`s within the
document are followed; a `$ref` to another file, and a `schemaFormat`
that is not JSON Schema (Avro, say), stop evic at start-up with a message
naming them.

## Health

```json
{ "status": "ok", "version": "0.1.0", "adapter": "webhook", "buffered": 3 }
```

`200` with `"status": "ok"` once evic is listening for events; `503` with
`"status": "starting"` before that. Wait for `200` before running tests:
an event published before then may not be caught. `buffered` is how many
events evic holds.

## Ingest

The webhook adapter is how events reach evic when there is no bus to
listen on: the service under test, an EventBridge API destination or an
SNS HTTP subscription posts them.

```sh
curl -X POST http://127.0.0.1:4010/v1/ingest \
  -H 'Content-Type: application/cloudevents+json' \
  -d '{"specversion":"1.0","type":"PaymentSettled","source":"payments-api","data":{"paymentId":"p-1"}}'
```

The body is one event or a JSON array of them, in any of the envelopes
[above](#one-shape-for-both-envelopes), up to 1 MiB. The answer is `202`
with `{"accepted": 1}`; a body evic cannot read as an event is refused
whole with `400` and `bad-event`, so the sender finds out. An accepted
event is queryable a moment later, not at once: poll for it.
