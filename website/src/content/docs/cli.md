---
title: Commands
description: "What each evic command does, its flags, what it prints and its exit codes."
---

What each evic command does, its flags and what it prints. Every command
bar `evic ui` takes `--json` and works with no terminal. Exit codes: `0` ok, `1` evic
could not do what was asked, `2` usage; an error carries a stable code,
listed in [errors.md](errors.md). `evic <command> --help` has the same
ground, [the last section](#commands-and-flags) is generated from it, and
[cheatsheet.md](cheatsheet.md) is the one-page version.

## `evic serve`

```sh
evic serve [--bus name [--pattern file]] [--addr 127.0.0.1:4010] [--contracts dir] [--buffer 1000] [--quiet]
evic serve --sns topic-arn [--addr …] [--contracts dir] [--buffer 1000] [--quiet]
evic serve --nats url [--subject subject]... [--reconnect 30s] [--addr …] [--contracts dir] [--buffer 1000] [--quiet]
evic serve --kafka brokers --topic topic... [--reconnect 30s] [--addr …] [--contracts dir] [--buffer 1000] [--quiet]
evic serve --rabbitmq url --exchange exchange... [--routing-key key]... [--reconnect 30s] [--addr …] [--contracts dir] [--buffer 1000] [--quiet]
evic serve --cloudflare-queue queue [--addr …] [--contracts dir] [--buffer 1000] [--quiet]
```

Listens for events and serves the [HTTP API](http-api.md) until
interrupted, then cleans up and exits `0`.

| Flag | Default | Means |
| --- | --- | --- |
| `--bus` | none | Listen on this Amazon EventBridge bus, by name or ARN, instead of `POST /v1/ingest`. See [Listening on a bus](#listening-on-a-bus) |
| `--pattern` | every event | A file holding an [EventBridge event pattern](https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-event-patterns.html); only matching events are caught. Needs `--bus` |
| `--sns` | none | Listen on this Amazon SNS topic, by its ARN, instead of `POST /v1/ingest`. See [Listening on an SNS topic](#listening-on-an-sns-topic) |
| `--nats` | none | Listen on this NATS server (`nats://host:port` or `tls://host:port`) instead of `POST /v1/ingest`. See [Listening on NATS](#listening-on-nats) |
| `--subject` | every subject | A NATS subject to listen on, wildcards allowed; repeat it for more. Needs `--nats` |
| `--kafka` | none | Read from this Apache Kafka cluster (`host:port` or `tls://host:port`, comma-separated) instead of `POST /v1/ingest`. See [Listening on Kafka](#listening-on-kafka) |
| `--topic` | none | A Kafka topic to read, from where it ends when evic starts; repeat it for more. Needs `--kafka`, which needs at least one |
| `--rabbitmq` | none | Listen on this RabbitMQ broker (`amqp://host:port/vhost` or `amqps://host:port/vhost`) instead of `POST /v1/ingest`. See [Listening on RabbitMQ](#listening-on-rabbitmq) |
| `--exchange` | none | A RabbitMQ exchange to bind evic's own queue to; repeat it for more. Needs `--rabbitmq`, which needs at least one |
| `--routing-key` | `#` | A binding key, used with every `--exchange`, `*` and `#` allowed; repeat it for more. Needs `--rabbitmq` |
| `--cloudflare-queue` | none | Pull this Cloudflare Queue, by name or ID, instead of `POST /v1/ingest`. See [Listening on a Cloudflare Queue](#listening-on-a-cloudflare-queue) |
| `--reconnect` | off | How long to keep trying to listen again when the connection to NATS, Kafka or RabbitMQ ends, such as `30s`. See [Reconnecting](#reconnecting) |
| `--addr` | `127.0.0.1:4010` | Where to listen. Port `0` picks a free one; the first line on stderr says which |
| `--contracts` | none | A directory of AsyncAPI 3 documents to [validate payloads](validation.md) against |
| `--buffer` | `1000` | How many events to keep; the oldest are dropped first, and sooner when what is held comes to more than about 256 MiB |
| `--quiet` | off | Do not log each event |

stdout stays empty. stderr gets a line saying where evic is listening,
then one line per event: its time, type and id, and `valid` or `INVALID`
with the reason when a contract covers it. On a terminal those lines
are coloured (set `NO_COLOR` to stop it). With `--json` each of those is
a JSON object instead, the first being
`{"listening": "http://127.0.0.1:4010", "adapter": "webhook", "contracts": [...]}`;
`adapter` is `eventbridge` with `--bus`, `sns` with `--sns`, `nats` with `--nats`, `kafka`
with `--kafka`, `rabbitmq` with `--rabbitmq` and `cloudflare` with `--cloudflare-queue`. That line is written only once events will be caught.

Without `--bus`, `--sns`, `--nats`, `--kafka`, `--rabbitmq` or `--cloudflare-queue`, events reach it at
`POST /v1/ingest`: see [Ingest](http-api.md#ingest). With any of them
there is no `/v1/ingest`.

## Listening on a bus

A bus cannot be read, only subscribed to. So `--bus` puts a rule on the
bus with an SQS queue as its target, both named `evic-<8 hex digits>`,
long-polls the queue, and removes the target, the rule and the queue when
evic stops: on Ctrl-C, on `SIGTERM`, and when starting fails partway.
Killed outright (`SIGKILL`, a lost machine) it cannot, so look for
`evic-` among the bus's rules and the SQS queues; the queue's messages
expire after an hour.

evic is ready when it says it is listening, and not before. EventBridge
applies a new rule a moment after accepting it, so evic publishes a probe
event (source `evic.probe`) to the bus each second until one comes back
through its own rule and queue, and gives up after a minute. Probes never
appear in `/v1/events`, but **other rules on the bus that match every
event will see them**. A `--pattern` is widened with `$or` to let the
probe through, so it must be a pattern `$or` can hold.

AWS is found as the AWS CLI finds it, the environment first:

| Setting | From |
| --- | --- |
| Credentials | `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN`; else static keys in the shared credentials file (`AWS_SHARED_CREDENTIALS_FILE`, `~/.aws/credentials`) or config file, for `AWS_PROFILE` or `default` |
| Region | `AWS_REGION`, `AWS_DEFAULT_REGION`, or `region` in the config file (`AWS_CONFIG_FILE`, `~/.aws/config`) |
| Endpoint | `AWS_ENDPOINT_URL_EVENTBRIDGE` and `AWS_ENDPOINT_URL_SQS`, `AWS_ENDPOINT_URL`, or `endpoint_url` in the config file: how an emulator is reached |
| CA bundle | `AWS_CA_BUNDLE`, or `ca_bundle` in the config file: for an emulator serving HTTPS with a CA of its own |

evic signs its own requests and holds no AWS SDK, so only static keys
are read: not SSO, assumed roles, `credential_process` or instance and
container roles. Bridge those with the AWS CLI:

```sh
eval "$(aws configure export-credentials --format env)"
evic serve --bus payments
```

The permissions it needs, and nothing wider:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["events:PutRule", "events:PutTargets", "events:RemoveTargets", "events:DeleteRule"],
      "Resource": "arn:aws:events:*:*:rule/payments/evic-*"
    },
    { "Effect": "Allow", "Action": "events:PutEvents", "Resource": "arn:aws:events:*:*:event-bus/payments" },
    {
      "Effect": "Allow",
      "Action": ["sqs:CreateQueue", "sqs:GetQueueAttributes", "sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:DeleteQueue"],
      "Resource": "arn:aws:sqs:*:*:evic-*"
    }
  ]
}
```

`payments` is the bus; on the default bus a rule's ARN is
`rule/evic-*`. `events:PutEvents` is for the probe. The queue's policy
lets `events.amazonaws.com` send to it only on behalf of evic's own rule.

## Listening on an SNS topic

A topic cannot be read either. So `--sns` creates an SQS queue named
`evic-<8 hex digits>`, subscribes it to the topic, long-polls the queue,
and removes the subscription and the queue when evic stops, as on a bus.
Killed outright it cannot, so look for `evic-` among the SQS queues and
the topic's subscriptions.

```sh
evic serve --sns arn:aws:sns:eu-west-2:123456789012:orders
```

The topic is named by its ARN, which says whose account and which region
it is in; `AWS_REGION` must be that region. AWS is found as it is for
[a bus](#listening-on-a-bus), with `AWS_ENDPOINT_URL_SNS` for an
emulator's SNS.

The subscription asks for [raw delivery](https://docs.aws.amazon.com/sns/latest/dg/sns-large-payload-raw-message-delivery.html),
so evic reads what was published and not SNS's notification around it:

- A CloudEvent or an EventBridge event (a rule with the topic as its
  target) is read as one.
- A message whose attributes are `ce-specversion`, `ce-type` and the
  rest is a CloudEvent in binary mode.
- Anything else is read whole as the payload, with the topic's name as
  its `type`.

What it does not do:

- **No probe.** evic is ready once SNS has accepted the subscription. It
  does not publish to the topic to prove it, because every other
  subscriber would receive that message.
- **No filter policy.** Every message on the topic is caught; narrow
  with `type` and `where` when asking.
- **Ten attributes.** SNS does not deliver a message with more than ten
  attributes to a raw subscription, so evic never sees one.
- A FIFO topic (`….fifo`) gets a FIFO queue.

The permissions it needs, and nothing wider:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": ["sns:Subscribe", "sns:Unsubscribe"], "Resource": "arn:aws:sns:*:*:orders" },
    {
      "Effect": "Allow",
      "Action": ["sqs:CreateQueue", "sqs:GetQueueAttributes", "sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:DeleteQueue"],
      "Resource": "arn:aws:sqs:*:*:evic-*"
    }
  ]
}
```

The queue's policy lets `sns.amazonaws.com` send to it only on behalf of
that topic.

## Listening on NATS

```sh
evic serve --nats nats://localhost:4222 --subject 'payments.>'
```

`--nats` makes evic a plain subscriber on the server: it connects,
subscribes to each `--subject` (or to `>`, every subject, when none is
given) and is ready once the server has confirmed the subscriptions.
Nothing is created on the server, so there is nothing to clean up, even
when evic is killed outright: the subscriptions end with the connection.

A subject follows NATS's rules: tokens separated by dots, `*` for one
token and `>` for all that follow. Quote it, or the shell reads the
wildcards.

| Setting | From |
| --- | --- |
| Address | `--nats`: `nats://host[:port]`, or `tls://host[:port]` to insist on TLS; the port is `4222` unless given, and a bare `host:port` is read as `nats://` |
| Credentials | In the address, `nats://user:password@host` or `nats://token@host`; else `NATS_USER` and `NATS_PASSWORD`, or `NATS_TOKEN` |
| CA certificate | `NATS_CA`: a PEM file, for a server whose certificate your machine does not already trust |

TLS is used when the address says `tls://` or the server requires it.
With `nats://` it is the server that says whether it does, before
anything is encrypted, so someone between evic and the server can have
the credentials sent in the clear: evic warns when credentials are about
to go to another machine that way, and `tls://` refuses a server that
does not encrypt. It warns likewise of a password sent to Kafka with
`PLAIN` and no `tls://`, and to RabbitMQ over `amqp://`.
evic never prints the address, so a password in it stays out of the logs.

What a message becomes:

- A CloudEvent, structured (JSON with `specversion`) or binary (`ce-`
  headers), is read as one, as on any other bus.
- Anything else is read whole as the payload, and **its subject is its
  type**: a message published to `payments.settled` is asked for with
  `type=payments.settled`. A body that is not JSON becomes a JSON string.

What it does not do:

- **JetStream.** evic hears messages as they are published, including
  those published to a stream's subjects, but it does not read a
  stream's history or use a consumer.
- **NKey, JWT (`.creds`) and client-certificate authentication.** A user
  and password or a token only.
- **Reconnect, unless asked to.** If the connection ends, evic stops
  with [E203](errors.md#e203) and does not go quiet: events published
  while it was away would be missing without a word. `--reconnect` has
  it subscribe again and say where the gap was: see
  [Reconnecting](#reconnecting).

evic holds no NATS client library: it speaks the protocol itself.

## Listening on Kafka

```sh
evic serve --kafka localhost:9092 --topic payments --topic refunds
```

`--kafka` makes evic a reader of each `--topic`: it asks the cluster
where the topic's partitions are and where each one ends, and reads
every partition from there, so it hears what is produced from the moment
it is ready and nothing from before. It joins no consumer group and
commits no offsets: nothing is created on the cluster, the topic's real
consumers are not disturbed, and there is nothing to clean up. A topic
must exist when evic starts.

| Setting | From |
| --- | --- |
| Brokers | `--kafka`: one or more `host[:port]`, separated by commas; the port is `9092` unless given. evic asks the first that answers for the rest of the cluster, then connects to the addresses the brokers advertise |
| TLS | `tls://host[:port]` in `--kafka`, for every broker or none |
| Credentials | `KAFKA_USERNAME` and `KAFKA_PASSWORD`, sent with SASL `PLAIN`; `KAFKA_SASL_MECHANISM` chooses `SCRAM-SHA-256` or `SCRAM-SHA-512` instead |
| CA certificate | `KAFKA_CA`: a PEM file, for brokers whose certificate your machine does not already trust |

What a message becomes:

- A CloudEvent, structured (JSON with `specversion`) or binary (`ce_`
  headers, as CloudEvents has them on Kafka), is read as one, as on any
  other bus.
- Anything else is read whole as the payload, and **its topic is its
  type**: a message produced to `payments` is asked for with
  `type=payments`. A value that is not JSON becomes a JSON string, and a
  record with no value has `null` for its payload. The key is not read.

What it does not do:

- **zstd.** Batches compressed with gzip, snappy or lz4 are read; a
  zstd one stops evic with [E203](errors.md#e203), which says so.
- **Schema registries.** A value in Avro or Protobuf is not decoded: it
  comes out as a string of the bytes.
- **Transactions.** A message is heard when it is written, whether or
  not its transaction goes on to commit.
- **OAuth, Kerberos, AWS IAM and client-certificate authentication.** A
  username and password only.
- **Follow a change of leader, or reconnect, unless asked to.** If a
  partition's leader moves or a connection ends, evic stops with
  [E203](errors.md#e203) and does not go quiet. `--reconnect` has it
  find the leaders again and read on from the offsets it had reached,
  so nothing is missed: see [Reconnecting](#reconnecting).
- **Brokers older than 0.11**, and partitions added after it starts.

evic holds no Kafka client library: it speaks the protocol itself.

## Listening on RabbitMQ

```sh
evic serve --rabbitmq amqp://localhost --exchange payments --routing-key 'payment.#'
```

`--rabbitmq` gives evic a queue of its own: it asks the broker for a
queue the broker names, binds it to each `--exchange` with each
`--routing-key`, and reads from it. So it hears a copy of what is
published from the moment it is ready, nothing from before, and the
queues your services read from are not touched: no consumer loses a
message to evic. The queue is exclusive to evic's connection and the
broker deletes it when the connection ends, so there is nothing to
clean up. An exchange must exist when evic starts; evic declares none.

| Setting | From |
| --- | --- |
| Broker | `--rabbitmq`: `amqp://host[:port][/vhost]`; the port is `5672` unless given, and a bare `host[:port]` is read as `amqp://` |
| Virtual host | The path of the address: `amqp://host/staging`. None is the default one, `/` |
| TLS | `amqps://host[:port][/vhost]`, on port `5671` unless given |
| Credentials | `user:password@` before the host, or `RABBITMQ_USER` and `RABBITMQ_PASSWORD`; `guest` and `guest` when neither is given, which RabbitMQ accepts from the same machine only |
| CA certificate | `RABBITMQ_CA`: a PEM file, for a broker whose certificate your machine does not already trust |

Which messages it hears is the exchange's business, as it is for any
queue:

- On a **topic** exchange a `--routing-key` is a pattern of words
  separated by dots, where `*` is one word and `#` any number. The
  default, `#`, is every message.
- On a **direct** exchange a key matches only itself, so name each one
  you want: `#` there is a literal key that nothing is published with.
- A **fanout** exchange ignores keys: evic hears everything.
- On a **headers** exchange evic binds without arguments, which matches
  every message.

What a message becomes:

- A CloudEvent, structured (JSON with `specversion`) or binary
  (`cloudEvents:` headers, as CloudEvents has them over AMQP; `ce-` and
  `ce_` are read too), is read as one, as on any other bus.
- Anything else is read whole as the payload, and **its routing key is
  its type**: a message published with `payment.settled` is asked for
  with `type=payment.settled`. One published with no routing key, as is
  usual on a fanout exchange, takes the exchange's name. A body that is
  not JSON becomes a JSON string.

What it does not do:

- **Read an existing queue.** That would take messages from the service
  that owns it. evic only ever reads its own.
- **Streams, and AMQP 1.0.** evic speaks AMQP 0-9-1, which every
  RabbitMQ release serves.
- **Client-certificate, OAuth and LDAP-specific authentication.** A
  username and password, sent with `PLAIN`.
- **Reconnect, unless asked to.** If the connection ends, the broker
  closes it or the queue is deleted, evic stops with
  [E203](errors.md#e203): its queue went with the connection, and what
  was published meanwhile with it. `--reconnect` has it declare and bind
  another and say where the gap was: see [Reconnecting](#reconnecting).

evic holds no AMQP client library: it speaks the protocol itself.

## Listening on a Cloudflare Queue

```sh
export CLOUDFLARE_ACCOUNT_ID=…  CLOUDFLARE_API_TOKEN=…
evic serve --cloudflare-queue payments-evic
```

`--cloudflare-queue` pulls a Cloudflare Queue over its HTTP pull API,
and acknowledges what it took. It is the one adapter that is not a
bystander: **pulling is consuming**. A queue hands each message to one
consumer, so what evic hears is gone from the queue, and anything else
pulling it will not see those messages. evic says so on stderr when it
starts. Give it a queue of its own:

- **A queue for evic**, which the publisher writes to as well as the
  real one, in the environments where evic runs. This is the
  arrangement to prefer.
- **The real queue, in a test environment**, where evic is the only
  consumer and the test is the only thing that cares what was sent.

To hear a queue that a Worker consumes, leave the queue alone and have
the Worker post to evic: [the cookbook](cookbook.md#catch-what-a-cloudflare-queue-carries)
has it.

evic creates nothing and changes nothing on the account. The queue must
already be set up to be pulled:

```sh
npx wrangler queues create payments-evic
npx wrangler queues consumer http add payments-evic
```

A queue with a consumer Worker is refused, and so is one with no
consumer: evic does not turn pulling on, because a queue has one kind of
consumer and that would take it from whatever was to consume it.

| Setting | From |
| --- | --- |
| Queue | `--cloudflare-queue`: the queue's name, or its 32-character ID |
| Account | `CLOUDFLARE_ACCOUNT_ID` |
| Token | `CLOUDFLARE_API_TOKEN`: an API token with **Queues: Edit** on the account. Reading alone is not enough: acknowledging a message writes to the queue. There is no flag for it, so it stays out of the shell's history and the process list |
| API address | `CLOUDFLARE_API_BASE_URL`, for a stand-in for the API; `https://api.cloudflare.com/client/v4` unless given. Over `http://` only to the same machine |

What a message becomes:

- A CloudEvent, structured (JSON with `specversion`), is read as one, as
  on any other bus. A queue's messages carry no headers, so there is no
  binary mode.
- Anything else is read whole as the payload, and **the queue's name is
  its type**: a message on `payments-evic` is asked for with
  `type=payments-evic` and a `where` on its fields. A body that is not
  JSON becomes a JSON string.
- A message sent as `json` (the default), `bytes` or `text` is read. One
  sent as `v8` holds what only the Workers runtime can decode: its
  `data` is a string of base64 that says nothing. Have the producer
  send it as `json`.

What to expect of it:

- **It asks once a second.** The pull API answers at once when the
  queue is empty, so an event is heard up to a second after it is sent,
  and evic asks about 86,400 times a day. Cloudflare bills each pull as
  an operation.
- **At least once.** A message is acknowledged after it is pulled; if
  the acknowledgement fails it is kept all the same, and the queue hands
  it over again after thirty seconds, so it is heard twice.
- **A failed pull is tried again.** Three in a row, three failed
  acknowledgements, or a refusal that will not change (the queue
  deleted, the token revoked) stop evic with [E203](errors.md#e203).
  `--reconnect` is not for this adapter: there is no connection to lose.
- **Nothing from before is skipped.** A queue keeps what was sent while
  nobody pulled, so evic hears the backlog first. On a queue of its own
  that is what the last run did not take.

evic holds no Cloudflare SDK: it makes the four HTTPS calls itself.

## Reconnecting

By default a lost connection to NATS, Kafka or RabbitMQ ends the run
with [E203](errors.md#e203). That is the safe failure for a test run:
evic would rather stop than have "no failure event was published" pass
because it was not listening.

`--reconnect 30s` keeps it running. When the connection ends evic tries
again, a quarter of a second later and then at doubling intervals up to
five seconds, for as long as the flag says; if the bus is not back by
then, it stops with E203 as before. It works on `serve`, `tail` and
`ui`, with `--nats`, `--kafka` and `--rabbitmq`. Deliveries over HTTP
have no connection to lose, and `--bus` and `--sns` poll and already try
a failed poll again, so with any of those the flag is refused.

What was published while evic was away depends on the bus:

| Bus | On reconnecting | What was published meanwhile |
| --- | --- | --- |
| Kafka | Finds each partition's leader again and reads on from the offset it had reached | Heard, once, in order within a partition. No gap |
| NATS | Subscribes to the same subjects again | Not heard: core NATS keeps nothing for a subscriber that was away. A gap |
| RabbitMQ | Declares a new queue and binds it as before | Not heard: the old queue went with the connection. A gap |

evic never hides a gap. While it is reconnecting, `/v1/health` answers
`503` with `"status": "reconnecting"`. Afterwards, an answer from
`/v1/events` whose question reaches back over the gap carries it in
`gaps`, and an `absent` window that would otherwise have held is
refused with `503` and the code `gap`: see
[Gaps](http-api.md#gaps-when-evic-was-not-listening). A cursor taken
once evic is listening again is past the gap, so the next test starts
clean.

stderr says when the connection ends and when evic is listening again,
and whether anything was missed. With `--json` those are
`{"reconnecting": true, "adapter": "nats", "reason": "…"}` and
`{"reconnected": true, "adapter": "nats", "away": "1.2s", "missed": true}`.
`evic ui` shows `reconnecting` in place of `live`, and counts the gaps
beside the events.

## `evic tail`

```sh
evic tail [bus] [--pattern file] [--addr 127.0.0.1:4010] [--contracts dir]
evic tail --sns topic-arn [--addr …] [--contracts dir]
evic tail --nats url [--subject subject]... [--reconnect 30s] [--addr …] [--contracts dir]
evic tail --kafka brokers --topic topic... [--reconnect 30s] [--addr …] [--contracts dir]
evic tail --rabbitmq url --exchange exchange... [--routing-key key]... [--reconnect 30s] [--addr …] [--contracts dir]
evic tail --cloudflare-queue queue [--addr …] [--contracts dir]
evic tail payments | jq 'select(.valid == false)'
```

Writes each event to stdout as one line of JSON, in the shape
`/v1/events` returns them. With a bus it listens there exactly as
`serve --bus` does, `--pattern` included; with `--sns` it subscribes a
queue to the topic exactly as `serve --sns` does; with `--nats` it subscribes
exactly as `serve --nats` does; with `--kafka` it reads the topics
exactly as `serve --kafka` does; with `--rabbitmq` it binds a queue
exactly as `serve --rabbitmq` does; with `--cloudflare-queue` it pulls
the queue exactly as `serve --cloudflare-queue` does, taking what it
hears off it; with none of them it listens for
deliveries to `POST /v1/ingest`. Nothing is kept: there is `/v1/health` (and
`/v1/ingest` when there is no bus or server), and no `/v1/events`. It runs
until interrupted, then cleans up and exits `0`.

## `evic ui`

```sh
evic ui [the flags of evic serve, bar --quiet]
```

`ui` is `serve` with a screen. It listens exactly as `serve` does, on
`POST /v1/ingest`, a bus, an SNS topic, NATS, Kafka, RabbitMQ or a Cloudflare Queue, and answers the same
[HTTP API](http-api.md) at the same address, so tests run against it
unchanged. What it adds is something to watch:

![evic ui: three events listed, the second one selected and marked as breaking its contract, with its envelope, the contract error and its payload beside the list](assets/evic-ui-poster.svg)

The list is every event evic holds, newest last, marked `✓` when it
matches its contract, `✗` when it breaks it and `·` when no contract
covers its type. Beside it (beneath it on a narrow terminal) is the
event under the cursor: its envelope, what its contract says, its
payload, and the request that asks evic for events of its type.

| Key | Does |
| --- | --- |
| `↑` `↓`, or `k` `j` | Move. `PgUp`, `PgDn` and space move a screen; `g` and `G`, or `Home` and `End`, go to the oldest and the newest |
| `/` | Filter. Text matches an event's type, source or id; text with a colon in it is a [`where` condition](where.md), such as `data.paymentId:p-1`. `Enter` applies it and `Esc` leaves it as it was |
| `i` | Show only events that break their contract |
| `Esc` | Clear the filter |
| `f` | Stop following the newest event, or start again. Moving up stops it, and reaching the newest starts it |
| `Tab` or `Enter` | Move to the detail, where the same keys scroll it, and back |
| `q` or `Ctrl-C` | Quit; evic cleans up as `serve` does and exits `0` |

`ui` is the one interactive command. It needs a terminal on its input
and its output, it has no `--json`, and without a terminal it exits `2`
with [E109](errors.md#e109): in a script or a pipeline use `serve`, or
`tail` for JSON lines. It draws in colour unless `NO_COLOR` is set. The
list holds `--buffer` events, as the API does.

## `evic demo`

```sh
evic demo [--addr 127.0.0.1:4010] [--every 1.5s] [--ui]
```

`demo` is `serve` with something to hear, for trying evic before there
is a bus or a service to point it at. It starts evic as `serve` does,
checks payloads against a built-in AsyncAPI contract, and runs a
made-up payments service beside it that delivers an event to
`POST /v1/ingest` every `--every`. Nothing is written, no bus is needed
and nothing leaves the machine.

| Flag | Default | Means |
| --- | --- | --- |
| `--addr` | `127.0.0.1:4010` | Where to listen. Port `0` picks a free one |
| `--every` | `1.5s` | How long the made-up service waits between events; at least `100ms` |
| `--ui` | off | Show the events on [`evic ui`](#evic-ui)'s screen in place of the log. Needs a terminal |

The service tells the same story over and over, six events a round:

| Event | Against its contract |
| --- | --- |
| `PaymentRequested`, then `PaymentSettled`, for one payment | valid |
| `ReceiptEmailed` | no contract covers it |
| `PaymentRequested` for a second payment | valid |
| `PaymentSettled` for it, with its amount as text | **invalid** |
| `PaymentRefunded` for the first payment | valid |

Payments are numbered from `p-1000`, events from `demo-1`, and the
source is `demo-payments`. It never publishes a `PaymentFailed`, though
the contract has one, so there is something to ask that did *not*
happen.

The HTTP API is the real one. From a second terminal:

```sh
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'
curl 'http://127.0.0.1:4010/v1/events?where=data.paymentId:p-1000'
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.currency:EUR'
curl 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=3s'
```

stderr is `serve`'s log, with those suggestions after its first line;
`--json` makes every line JSON and leaves the suggestions out. It runs
until interrupted and exits `0`. `--ui` without a terminal is
[E109](errors.md#e109).

## `evic mock`

```sh
evic mock --contracts dir [--every 1.5s] [--to url] [--source evic-mock] [--addr 127.0.0.1:4010] [--buffer 1000] [--quiet]
```

`mock` stands in for a service that is not there: not written yet, not
runnable on this machine, or not worth starting for the test in hand.
It is `serve` with a publisher made from `--contracts`. For each message
in those AsyncAPI 3 documents it makes an event and delivers it to its
own `POST /v1/ingest`, so `/v1/events`, `absent` and the contracts'
verdicts all work as they do for the real service.

| Flag | Default | Means |
| --- | --- | --- |
| `--contracts` | none; required | The AsyncAPI 3 documents to make events from, and to [validate](validation.md) them against |
| `--every` | `1.5s` | How long to wait between events, going round the messages in name order; at least `100ms`. `0` publishes only when asked |
| `--to` | none | Also post each event to this address, as a structured CloudEvent: the consumer under test |
| `--source` | `evic-mock` | Who the events say they are from |
| `--addr` | `127.0.0.1:4010` | Where to listen. Port `0` picks a free one |
| `--buffer` | `1000` | How many events to keep; the oldest are dropped first |
| `--quiet` | off | Do not log each event |

Where a payload comes from:

1. **The message's own examples**, when it has any: the `payload` of
   each entry under `examples`, taken in turn. Whoever wrote the
   contract knows what a real event looks like, so this is the better
   mock.
2. **Its schema**, otherwise: every property, with a value of its type.
   A `const`, `default`, `enum` or schema-level `examples` gives the
   value; a `format` gives one in that format; `minimum`, `maximum`,
   `minLength`, `maxLength` and `minItems` are kept to; the first of a
   `oneOf` or `anyOf` is taken; an `allOf` is merged. A string's
   `pattern` is met by the shortest text that matches it
   (`^[0-9a-f]{2}-[0-9a-f]{4}$` gives `aa-aaaa`), when the pattern is one
   that can be written out: not a lookahead or a backreference.

A message whose payload [describes the whole CloudEvent](validation.md#a-message-that-describes-the-whole-cloudevent)
is published as the CloudEvent its contract has, with the attributes the
schema asks for beside `data`, the mock's own `id` and `time`, and
`--source` unless the contract fixes another.

A built payload does not follow `uniqueItems`, `minProperties` or a
condition (`if`, `not`, `dependentRequired`). `mock` checks each payload against its own
contract when it starts and names those that do not hold; they are
published all the same, and marked `INVALID` like any event that breaks
its contract. Give those messages an example.

Events are numbered from `mock-1`.

### Asking for an event

A test usually wants one particular event, not the next one round.
`POST /v1/mock` publishes it now, with `data` laid over the payload:

```sh
curl http://127.0.0.1:4010/v1/mock                                    # what it can publish
curl -d '{"type":"PaymentSettled","data":{"paymentId":"p-1"}}' http://127.0.0.1:4010/v1/mock
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1'
```

With `--every 0` nothing is published that was not asked for, which is
what a test wants: an `absent` window then holds unless the test itself
caused an event. The route is in [the HTTP API](http-api.md#mock).

### Testing a consumer

`--to` turns it round. The service that *handles* the events is the one
under test, and evic is its publisher:

```sh
evic mock --contracts ./asyncapi --every 0 --to http://localhost:8080/events
curl -d '{"type":"PaymentSettled"}' http://127.0.0.1:4010/v1/mock
```

The answer says how the consumer took the event (`to.status`). A
consumer that cannot be reached, or answers with an error, is reported
on stderr and does not stop the mock.

## `evic check`

```sh
evic check --contracts dir [-C dir] [--strict] [--format text|json|github|sarif]
```

`check` says what is wrong before anything runs. It listens to nothing
and sends nothing: it reads files and reports, one finding a line, each
with its file, its line and the rule it broke.

```text
asyncapi/payments.yaml:24: error: example 2 of PaymentSettled breaks its own schema: data.paymentId: type: 7 has type "integer", want "string" (bad-example)
features/settlement.feature:12: warning: no contract has a message named "PaymentSetled" (did you mean PaymentSettled?): nothing can match (unknown-type)
checked 1 document, 2 messages, 5 requests, 11 steps: 1 error and 1 warning
```

| Flag | Default | Means |
| --- | --- | --- |
| `--contracts` | none; required | The AsyncAPI 3 documents to check |
| `-C`, `--dir` | none | Also check the `.http` and `.feature` files of the project in this directory against the contracts |
| `--strict` | off | Exit `1` when there are warnings, not only errors |
| `-f`, `--format` | `text` | How the findings are printed: `text`, `json` (the same as `--json`), `github` or `sarif` |

It exits `0` when there are no errors, and `1` with
[E206](errors.md#e206) when there are. With `--json` the report is one
object on stdout: `ok`, `errors`, `warnings`, `documents`, `messages`
(the event types the contracts cover), `requests` and `steps` when `-C`
was given, and `findings`, each with `file`, `line`, `severity`, `rule`
and `message`. The rule names are stable; the messages are for a person.

`--format github` prints each finding as a
[workflow command](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-commands),
which GitHub Actions shows on the pull request at the line it is about,
and the summary line after them. `--format sarif` prints a
[SARIF](https://docs.oasis-open.org/sarif/sarif/v2.1.0/sarif-v2.1.0.html) 2.1.0 log, with a rule for
each one a finding was reported under, for a code scanning upload. Both
give a file beneath the working directory as a path relative to it, so
run `check` from the root of the repository. Neither changes the exit
code, and `--json` cannot be given with either.

### The contracts

`serve --contracts` stops at the first thing wrong with a contract,
because it needs all of them or none. `check` reads the same directory
the same way and goes on:

| Rule | Severity | Reported when |
| --- | --- | --- |
| `unreadable` | error | A `.yaml`, `.yml` or `.json` file is not YAML or JSON |
| `asyncapi-version` | error | A document's `asyncapi` version is not 3 |
| `bad-ref` | error | A `$ref` leads nowhere, round in a circle, or to a file [evic does not follow it to](validation.md#which-documents-are-read) |
| `bad-schema` | error | A payload schema does not compile, or is in a `schemaFormat` evic does not validate |
| `duplicate-message` | error | Two messages have one name, so an event's type would not say which it is |
| `no-messages` | error | Nothing under `--contracts` has a message with a payload |
| `bad-example` | error | One of a message's examples breaks the message's own schema |
| `no-payload` | warning | A message has no payload: its events get no verdict |
| `example-needed` | warning | A message gives no example and [`evic mock`](#evic-mock) cannot build a valid payload from its schema, usually because of `uniqueItems`, a condition or a `pattern` that cannot be written out |
| `ambiguous-type` | warning | Two messages fix the same CloudEvent `type`: its events get no verdict |

### The project

With `-C`, `check` also reads what a project asks of evic: each request
to `/v1/events`, `/v1/events/search` and `POST /v1/mock` in its `.http`
files, by query string or JSON body. A request written out in full is
checked where it is. One that a `# @step` phrase fills in, as those
[`evic init --apic`](#evic-init---apic) writes are, is checked once for
each step of a `.feature` file that uses the phrase, with what the step
says, and reported at the step.

| Rule | Severity | Reported when |
| --- | --- | --- |
| `bad-where` | error | A condition is not [`<path>:<value>`](where.md): evic would answer `400` |
| `unknown-type` | warning | A request asks for a type no contract has a message for. An error on `POST /v1/mock`, which answers `400` |
| `unknown-field` | warning | A condition names a field beneath `data` that the type's message does not declare, or, with no type, that no message declares |

The two warnings are how a test goes wrong quietly. `a PaymentSetled
event is published` times out with nothing to say why, and `no
PaymentSetled event is published` passes for ever. They are warnings
because they can be meant: contracts need not cover every event, and
JSON Schema allows a property nobody listed unless
`additionalProperties` is `false`. A schema that lists no properties, or
says `additionalProperties`, is never reported against. In CI, where a
slip should fail the build, add `--strict`.

A value that is still a variable when the file is read, apic's
`{{name}}` or a scenario outline's `<name>`, is left alone: `check`
reads what is written and runs nothing. Directories whose names start
with a dot, and `node_modules`, are not read.

## `evic init --apic`

```sh
evic init --apic [-C dir] [--url http://127.0.0.1:4010] [--force]
```

Writes `events.http` into an apic project: requests against evic, each
with a step phrase.

| Phrase | Does |
| --- | --- |
| `I am watching for events` | Captures a cursor; later phrases see only events heard after it |
| `a {type} event is published for {field} {value}` | Polls (`# @retry 20 250ms`) until an event of that type has `data.<field>` equal to the value; fails if its payload broke its contract |
| `no {type} event is published for {field} {value}` | Watches for three seconds and fails if one turns up |
| `I list the events` | Everything heard since watching began |

`{field}` is a path beneath `data`, so `customer.id` works. The file is
yours afterwards: add phrases in your own words beside these, and change
the window or the retry to suit. `--url` sets the file's `evicUrl`, which
an environment in `http-client.env.json` can override. An existing
`events.http` is left alone unless `--force` is given.

## `evic init --agents`

```sh
evic init --agents [-C dir] [--url http://127.0.0.1:4010] [--no-skill] [--no-mcp] [--force]
```

Sets a project up for AI agents in one command: it installs
[the Agent Skills](#evic-skill) as `evic skill install` does, and
registers the MCP server in `.mcp.json` as
[`evic mcp install`](#evic-mcp-install) does. It can be run again: a
skill that is installed already is kept as it is (`--force` replaces
it), and the other servers in `.mcp.json` are left alone. `--no-skill`
and `--no-mcp` leave either half out, and `--url` is the `evic serve`
the MCP server will ask. Given with `--apic`, both are done. It prints
`wrote` for each file it wrote and `kept` for what it left as it found
it.

## `evic version`

Prints `evic <version>`, or `{"version": "..."}` with `--json`.
`evic --version` does the same.

## `evic completion`

```sh
evic completion bash|zsh|fish|powershell
```

Prints a completion script for that shell; `evic completion <shell>
--help` says where to put it. The release archives and packages carry
the bash, zsh and fish scripts ready-made.

## `evic mcp`

```sh
evic mcp [--url http://127.0.0.1:4010] [--http host:port [--token token]]
claude mcp add evic -- evic mcp
```

A [Model Context Protocol](https://modelcontextprotocol.io/) server on
stdin and stdout, for an agent that calls tools rather than running
commands. It holds nothing itself: its tools ask the `evic serve`
listening at `--url`, over the same [HTTP API](http-api.md) an
`events.http` file uses.

| Tool | Takes | Returns |
| --- | --- | --- |
| `events` | `type`, `where` (an array of `<path>:<value>`), `since`, `absent`, all optional | What `POST /v1/events/search` returns: `count`, `cursor`, `events`, `absent` when a window was asked for, and `gaps` when evic was away. A window over a [gap](http-api.md#gaps-when-evic-was-not-listening) is a tool error |
| `health` | nothing | What `GET /v1/health` returns |
| `mock` | `type` and `data`, both optional | With no `type`, what `GET /v1/mock` returns: the types an `evic mock` can publish. With one, it publishes an event of that type, `data` laid over its payload, and returns what [`POST /v1/mock`](http-api.md#mock) does |

`events` and `health` only read; `mock` publishes when given a `type`,
and is a tool error with the code `not-a-mock` when `--url` is an `evic
serve`, which has no contracts to publish from. A request evic refuses (a bad `where`, say) comes back as
a tool error carrying evic's own error body, so the agent can correct
it; when evic cannot be reached the error carries the code
[E205](errors.md#e205), and `evic mcp` keeps running, so start `evic
serve` and call again. `--json` changes nothing: the protocol is JSON
already. evic speaks the protocol itself rather than through an SDK.

### Over HTTP

```sh
evic mcp --http 127.0.0.1:4020
EVIC_MCP_TOKEN=... evic mcp --http 0.0.0.0:4020
```

`--http` serves the same tools over the protocol's
[streamable HTTP transport](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports#streamable-http)
at `/mcp` of that address, for an agent on another machine or in a
container, and runs until interrupted. A client posts a message and is
answered with JSON; evic keeps no session and opens no stream, so `GET`
and `DELETE` are `405`.

| Flag | Default | Means |
| --- | --- | --- |
| `--http` | none: stdin and stdout | The `host:port` to serve at. Port `0` picks a free one |
| `--token` | `$EVIC_MCP_TOKEN` | The bearer token a client must send, as `Authorization: Bearer <token>`; `401` without it |

On a loopback address no token is needed, and a web page in a browser
is refused as [`evic serve`](http-api.md) refuses one: by `Origin`,
`Sec-Fetch-Site` and the name it asked for. On any other address a
token is required, and `evic mcp` exits `2` with
[E101](errors.md#e101) without one: whoever can call the tools can
read every event evic holds, and publish through an `evic mock`. The
token is compared in constant time, and travels in clear text unless
something in front of evic terminates TLS, so off this machine put it
behind a proxy that does. Prefer the environment variable to the flag,
which other users of the machine can see in the process list.

It prints the address it is listening on, or with `--json` one object,
`{"listening": "http://127.0.0.1:4020/mcp", "auth": "none"}`, where
`auth` is `bearer` when a token is wanted.

### `evic mcp install`

```sh
evic mcp install [dir] [--to file]... [--url http://127.0.0.1:4010]
```

Registers the server with the agents of a project, by adding an `evic`
entry under `mcpServers` in `.mcp.json` of `dir` (the current directory
when none is given), the file Claude Code and other clients read:

```json
{
  "mcpServers": {
    "evic": {
      "command": "evic",
      "args": ["mcp"]
    }
  }
}
```

Every other server in the file, and anything else it holds, is kept. A
`--url` other than the default is written into `args`, and `--to`,
which can be repeated, names another file of the same shape beneath the
project, such as `.cursor/mcp.json`. Running it again replaces the
`evic` entry and nothing else, and says `unchanged` when there was
nothing to replace. A file that is not a JSON object, one outside the
project and a symbolic link are refused with
[E112](errors.md#e112).

A client that installs servers from a catalogue finds evic in the
[MCP registry](https://registry.modelcontextprotocol.io/) as
`io.github.hungovercoders/evic`: the `ghcr.io/hungovercoders/evic`
image running `evic mcp`. From inside a container `127.0.0.1` is the
container, so the listing points `--url` at
`http://host.docker.internal:4010`, the machine Docker runs on. Docker
Desktop forwards that to the host's own loopback address. On Linux it
is the Docker bridge, which an `evic serve` on `127.0.0.1` does not
hear: start it with `--addr 0.0.0.0:4010`, where anyone who can reach
the machine can read its events, or run `evic mcp` from the binary
instead.

## `evic skill`

```sh
evic skill [name] [--json]
evic skill install [name] [-C dir] [--force]
```

Prints `SKILL.md` of an [Agent Skill](https://agentskills.io/), a
briefing an AI agent reads before it starts; `--json` gives every file
of it, and the names of the skills evic carries:

| Name | Briefs an agent on |
| --- | --- |
| `evic` (when no name is given) | Working with events through evic: the mark, act, ask loop and what the answers mean |
| `event-design` | Designing events and their AsyncAPI document, each decision with the evic check that proves it |
| `event-security` | Securing events: what must not be in a payload, who may publish and subscribe, signed webhooks, replays, poison messages and keeping evic off production |

`install` writes every skill, or the one named, into
`.claude/skills/<name>` and `.agents/skills/<name>` of the project,
where agents that load skills find them. It leaves an installed copy
alone unless `--force` is given, and then writes nothing at all. The
skills are the directories under `skills/` of this repository, compiled
into the binary; the `references/cheatsheet.md` of `evic` is
[the cheat sheet](cheatsheet.md).

## Commands and flags

<!-- BEGIN GENERATED: go run ./scripts/clidocs (task docs:cli) rewrites this section; edit the flags in internal/cli instead -->

Every command also takes the global flags:

| Flag | Default | Means |
| --- | --- | --- |
| `--json` |  | machine-readable JSON output |

### `evic check`

Read the contracts, and what a project asks of evic, and say what is wrong before anything runs.

```sh
evic check [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `--contracts` |  | directory of AsyncAPI 3 documents to check |
| `-C, --dir` |  | also check the .http and .feature files of the project in this directory against the contracts |
| `-f, --format` | `text` | how the findings are printed: text, json, github or sarif |
| `--strict` |  | exit 1 when there are warnings, not only errors |

### `evic demo`

Try evic with no setup: a made-up payments service publishes events to it.

```sh
evic demo [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `--addr` | `127.0.0.1:4010` | address to listen on (port 0 picks a free one) |
| `--every` | `1.5s` | how long the made-up service waits between events |
| `--ui` |  | show the events on the full-screen terminal UI in place of the log (needs a terminal) |

### `evic init`

Set a project up for evic: events.http for apic, the skills and MCP server for agents.

```sh
evic init [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `--agents` |  | install the Agent Skills and register the MCP server in .mcp.json |
| `--apic` |  | write events.http for an apic project |
| `-C, --dir` | `.` | the project's directory |
| `--force` |  | overwrite an existing events.http and installed skills |
| `--no-mcp` |  | with --agents, do not register the MCP server |
| `--no-skill` |  | with --agents, do not install the Agent Skills |
| `--url` | `http://127.0.0.1:4010` | where evic serve listens, for the file's evicUrl and the MCP server |

### `evic mcp`

Serve evic's events to an AI agent as Model Context Protocol tools.

```sh
evic mcp [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `--http` |  | serve the streamable HTTP transport at /mcp of this host:port, in place of stdin and stdout |
| `--token` |  | with --http, the bearer token a client must send (default $EVIC_MCP_TOKEN); required off the loopback interface |
| `--url` | `http://127.0.0.1:4010` | where evic serve is listening |

### `evic mcp install`

Register the server in the project's .mcp.json for the agents that read it.

```sh
evic mcp install [dir] [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `--to` | `[]` | file under dir to write instead of .mcp.json (repeatable) |
| `--url` | `http://127.0.0.1:4010` | where evic serve is listening, written into the entry when it is not the default |

### `evic mock`

Stand in for a service that is not there: publish events made from its AsyncAPI contracts.

```sh
evic mock [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `--addr` | `127.0.0.1:4010` | address to listen on (port 0 picks a free one) |
| `--buffer` | `1000` | how many events to keep; the oldest are dropped first |
| `--contracts` |  | directory of AsyncAPI 3 documents to make the events from, and to validate payloads against |
| `--every` | `1.5s` | how long to wait between events; 0 publishes only when POST /v1/mock asks |
| `--quiet` |  | do not log each event to stderr |
| `--source` | `evic-mock` | who the events say they are from |
| `--to` |  | also post each event, as a structured CloudEvent, to this address: the consumer under test |

### `evic serve`

Listen for events and answer questions about them over HTTP.

```sh
evic serve [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `--addr` | `127.0.0.1:4010` | address to listen on (port 0 picks a free one) |
| `--buffer` | `1000` | how many events to keep; the oldest are dropped first |
| `--bus` |  | listen on this EventBridge bus (a name or an ARN) instead of POST /v1/ingest |
| `--cloudflare-queue` |  | listen on this Cloudflare Queue, by name or ID, instead of for deliveries; it must be set up for HTTP pull, and evic takes what it hears off the queue (needs CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN) |
| `--contracts` |  | directory of AsyncAPI 3 documents to validate payloads against |
| `--exchange` | `[]` | RabbitMQ exchange to bind a queue of evic's own to; repeat for more (with --rabbitmq) |
| `--kafka` |  | read from this Kafka cluster (host:port or `tls://host:port`, comma-separated) instead of POST /v1/ingest |
| `--nats` |  | listen on this NATS server (`nats://host:port` or `tls://host:port`) instead of POST /v1/ingest |
| `--pattern` |  | file holding an EventBridge event pattern; with --bus, only matching events are caught |
| `--quiet` |  | do not log each event to stderr |
| `--rabbitmq` |  | listen on this RabbitMQ broker (`amqp://host:port/vhost` or `amqps://host:port/vhost`) instead of POST /v1/ingest |
| `--reconnect` | `0s` | keep trying this long to listen again when the connection to NATS, Kafka or RabbitMQ ends, such as 30s; the default is to stop with E203 |
| `--routing-key` | `[]` | binding key for each exchange, * and # allowed; repeat for more (with --rabbitmq; default #, every message on a topic exchange) |
| `--sns` |  | listen on this Amazon SNS topic (its ARN) instead of POST /v1/ingest |
| `--subject` | `[]` | NATS subject to listen on, wildcards allowed; repeat for more (with --nats; default every subject) |
| `--topic` | `[]` | Kafka topic to read, from where it ends now; repeat for more (with --kafka) |

### `evic skill`

Print an Agent Skill that briefs an AI agent on evic, or on designing or securing events.

```sh
evic skill [name]
```

### `evic skill install`

Write the skills into a project, where agents that load skills find them.

```sh
evic skill install [name] [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `-C, --dir` | `.` | the project's directory |
| `--force` |  | replace an installed skill |

### `evic tail`

Print events as JSON lines as they arrive.

```sh
evic tail [bus] [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `--addr` | `127.0.0.1:4010` | address to listen on (port 0 picks a free one) |
| `--cloudflare-queue` |  | listen on this Cloudflare Queue, by name or ID, instead of for deliveries; it must be set up for HTTP pull, and evic takes what it hears off the queue (needs CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN) |
| `--contracts` |  | directory of AsyncAPI 3 documents to validate payloads against |
| `--exchange` | `[]` | RabbitMQ exchange to bind a queue of evic's own to; repeat for more (with --rabbitmq) |
| `--kafka` |  | read from this Kafka cluster (host:port or `tls://host:port`, comma-separated) instead of a bus or POST /v1/ingest |
| `--nats` |  | listen on this NATS server (`nats://host:port` or `tls://host:port`) instead of a bus or POST /v1/ingest |
| `--pattern` |  | file holding an EventBridge event pattern; with a bus, only matching events are printed |
| `--rabbitmq` |  | listen on this RabbitMQ broker (`amqp://host:port/vhost` or `amqps://host:port/vhost`) instead of a bus or POST /v1/ingest |
| `--reconnect` | `0s` | keep trying this long to listen again when the connection to NATS, Kafka or RabbitMQ ends, such as 30s; the default is to stop with E203 |
| `--routing-key` | `[]` | binding key for each exchange, * and # allowed; repeat for more (with --rabbitmq; default #, every message on a topic exchange) |
| `--sns` |  | listen on this Amazon SNS topic (its ARN) instead of a bus or POST /v1/ingest |
| `--subject` | `[]` | NATS subject to listen on, wildcards allowed; repeat for more (with --nats; default every subject) |
| `--topic` | `[]` | Kafka topic to read, from where it ends now; repeat for more (with --kafka) |

### `evic ui`

Listen as serve does, and watch the events arrive on a full-screen terminal UI.

```sh
evic ui [flags]
```

| Flag | Default | Means |
| --- | --- | --- |
| `--addr` | `127.0.0.1:4010` | address to listen on (port 0 picks a free one) |
| `--buffer` | `1000` | how many events to keep; the oldest are dropped first |
| `--bus` |  | listen on this EventBridge bus (a name or an ARN) instead of POST /v1/ingest |
| `--cloudflare-queue` |  | listen on this Cloudflare Queue, by name or ID, instead of for deliveries; it must be set up for HTTP pull, and evic takes what it hears off the queue (needs CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN) |
| `--contracts` |  | directory of AsyncAPI 3 documents to validate payloads against |
| `--exchange` | `[]` | RabbitMQ exchange to bind a queue of evic's own to; repeat for more (with --rabbitmq) |
| `--kafka` |  | read from this Kafka cluster (host:port or `tls://host:port`, comma-separated) instead of POST /v1/ingest |
| `--nats` |  | listen on this NATS server (`nats://host:port` or `tls://host:port`) instead of POST /v1/ingest |
| `--pattern` |  | file holding an EventBridge event pattern; with --bus, only matching events are caught |
| `--rabbitmq` |  | listen on this RabbitMQ broker (`amqp://host:port/vhost` or `amqps://host:port/vhost`) instead of POST /v1/ingest |
| `--reconnect` | `0s` | keep trying this long to listen again when the connection to NATS, Kafka or RabbitMQ ends, such as 30s; the default is to stop with E203 |
| `--routing-key` | `[]` | binding key for each exchange, * and # allowed; repeat for more (with --rabbitmq; default #, every message on a topic exchange) |
| `--sns` |  | listen on this Amazon SNS topic (its ARN) instead of POST /v1/ingest |
| `--subject` | `[]` | NATS subject to listen on, wildcards allowed; repeat for more (with --nats; default every subject) |
| `--topic` | `[]` | Kafka topic to read, from where it ends now; repeat for more (with --kafka) |

### `evic version`

Print the version.

```sh
evic version
```

<!-- END GENERATED -->
