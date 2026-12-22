---
name: evic
description: Check which events a service published, with evic, the command-line tool that catches events and answers questions about them over HTTP. Use this whenever a task is to prove, test or debug that an API call or a job published an event (or did not), to assert on an event's payload or validate it against an AsyncAPI contract, to watch an Amazon EventBridge bus, or to write Gherkin steps about events in a project that has an `events.http` file, even when the user does not name evic.
---

# evic

evic listens for events, keeps what it heard in memory and answers
questions about them over a small HTTP API. A test can then say "this
call caused that event" with whatever HTTP client it already has: apic,
curl, or the `events` tool of `evic mcp` (`evic mcp install` registers
it in the project's `.mcp.json`). Run `evic version` to check it
is installed.

## The loop

Asking about events always goes the same way, because an event arrives a
moment after the call that caused it and evic may hold older ones:

```sh
evic serve --contracts ./asyncapi &                       # or: evic serve --bus <name>
curl -s localhost:4010/v1/health                          # wait for 200: only then is anything caught
cursor=$(curl -s localhost:4010/v1/events | jq -r .cursor)   # 1. mark now
# 2. do the thing that should publish
curl -s "localhost:4010/v1/events?since=$cursor&type=PaymentSettled&where=data.paymentId:p-1"   # 3. ask
```

- `count` is how many matched. `0` straight after the action usually
  means "not yet": ask again for a few seconds before concluding nothing
  was published.
- To assert that nothing is published, add `absent=3s`. evic watches
  that long and answers the moment a match turns up; `absent.held` is
  `true` when none did. Do not retry an absent request. A `503` with the
  code `gap` means evic was reconnecting to its bus (`--reconnect`) for
  part of what was asked about and cannot say: take a new cursor and
  run the scenario again.
- Always pass `since`. Without it you are asking about every event evic
  holds, including ones from before your action.
- `events[].valid` is the payload against its AsyncAPI message: `false`
  comes with `errors` (a path and a reason); `null` means no contract
  covers that type, which is not a pass.

A `where` condition is `<path>:<value>`, the path starting with `id`,
`type`, `source`, `time` or `data` (`data.customer.id:c-9`). Repeat
`where` to require several. A parameter evic does not know is refused
with `400`, so a typo cannot make a check pass. The cheat sheet in
`references/cheatsheet.md` has every parameter and the answer's fields.

`evic demo` is `evic serve` with a made-up payments service publishing
to it and a built-in contract: use it to try a question before there is
a real service, not in a test.

`evic ui` is `evic serve` with a full-screen display for a person. It
needs a terminal, so do not start it yourself: use `evic serve`.

## Where events come from

- `evic serve` with no bus flag: the service under test (or you) posts
  events to `POST /v1/ingest`, as CloudEvents or EventBridge envelopes.
- `evic serve --nats <url> --subject '<subject>'`: evic subscribes to
  those NATS subjects. A message that is not a CloudEvent has its
  subject as its `type`.
- `evic serve --kafka <brokers> --topic <topic>`: evic reads those Kafka
  topics from where they end when it starts, with no consumer group. A
  message that is not a CloudEvent has its topic as its `type`.
- `evic serve --rabbitmq <url> --exchange <exchange>`: evic binds a
  queue of its own to those RabbitMQ exchanges (`--routing-key` narrows
  it; the default is `#`), and the broker deletes it when evic stops. A
  message that is not a CloudEvent has its routing key as its `type`.
- `evic serve --cloudflare-queue <queue>`: evic pulls that Cloudflare
  Queue and takes what it hears off it, so use a queue of evic's own,
  set up for HTTP pull; never one a service consumes. Needs
  `CLOUDFLARE_ACCOUNT_ID` and `CLOUDFLARE_API_TOKEN`. A message that is
  not a CloudEvent has the queue's name as its `type`.
- `evic serve --sns <topic-arn>`: evic subscribes a temporary SQS queue
  named `evic-…` to that Amazon SNS topic, with the same AWS settings as
  `--bus`. A message that is not a CloudEvent or an EventBridge event
  has the topic's name as its `type`.
- `evic serve --bus <name>`: evic subscribes to that Amazon EventBridge
  bus through a temporary rule and SQS queue named `evic-…`, and removes
  them when it stops. It needs `AWS_REGION` and credentials in the
  environment; `AWS_ENDPOINT_URL` points it at an emulator. Stop it with
  Ctrl-C or `SIGTERM`, never `kill -9`, or the rule and queue are left
  behind.

Either way the payload is under `data` and the event's name under
`type`, so the questions are the same. `evic tail [bus]` prints events
as JSON lines instead of keeping them, which is the quick way to see
what a bus carries.

## When the service is not there

`evic mock --contracts <dir>` is `evic serve` with a publisher: it makes
an event for each message of the AsyncAPI documents, from the message's
examples or its schema. Ask for the one a test needs, with `data` laid
over the payload, and then query it as any other event:

```sh
evic mock --contracts ./asyncapi --every 0 &
curl -d '{"type":"PaymentSettled","data":{"paymentId":"p-1"}}' http://127.0.0.1:4010/v1/mock
```

The `mock` tool of `evic mcp` does both. `GET /v1/mock` lists the types it can publish and whether each built
payload holds to its contract. `--to <url>` posts every event to a
consumer as well, to test the service that handles them.

## Before anything runs

`evic check --contracts <dir> -C <project> --json` reads files and
nothing else. It reports every problem in the contracts (`serve` stops
at the first), and holds each type and field the project's `.http`
requests and feature steps ask about against them. Run it after writing
a step or a contract: a mistyped type makes "a … event is published"
time out and "no … event is published" pass for ever, and `check` names
it with its file and line. Exit `1` and `E206` mean errors; `--strict`
counts warnings too.

## In an apic project

If the project has `events.http` (or run `evic init --apic` to write
it), features can use its phrases and `apic test` runs them:

```gherkin
Given I am watching for events
When the payment is settled
Then a PaymentSettled event is published for paymentId "{{paymentId}}"
And no PaymentFailed event is published for paymentId "{{paymentId}}"
```

`events.http` is the project's own file: add a phrase by adding a
request with a `# @step` line, beside the ones that are there.
Writing and running the requests themselves is
[apic](https://apic.sh/)'s side: `apic skill install` adds its skill beside
this one.

## When something fails

Every command bar `evic ui` takes `--json` and exits `0` ok, `1` failed, `2` usage.
With `--json` an error is one object on stderr, `{"error", "exit",
"code", "hint", "docs"}`: branch on `code` (`E103` the address is taken,
`E201` AWS settings are missing, `E202` the bus could not be listened
to), not on the wording. `evic serve --json` logs one JSON object per
line on stderr, the first being `{"listening": "<url>", …}`: read the
URL from it when you start evic on `--addr 127.0.0.1:0`.

Do not bind evic to a public address, and do not point it at a
production bus: its API has no authentication, and anyone who can reach
it can read every event it holds.
