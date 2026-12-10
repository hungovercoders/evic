---
title: "Lesson 6: Listen on a real bus"
description: "Lesson 6: point evic at EventBridge, SNS, Kafka, NATS or RabbitMQ, and know what it creates there and what it removes."
---
**Goal.** Point evic at a real bus, and know what it puts there, what it
takes away, and what a lost connection does.

So far events were delivered to evic over HTTP. A service that publishes
to a bus needs evic to subscribe to that bus instead. Nothing else
changes: the questions, the answers and your tests are the same.

## You will need

- evic installed ([lesson 1](01-what-is-evic.md)), `curl` and `jq`
- For step 2, Docker and `nc` (netcat), to run a NATS server and publish
  to it. The other steps need nothing.

## Steps

### 1. One flag per bus

| Bus | Start evic with | What evic does there |
| --- | --- | --- |
| Amazon EventBridge | `--bus <name>` | Adds a rule and an SQS queue named `evic-<random>`, and removes both when it stops |
| Amazon SNS | `--sns <topic-arn>` | Subscribes an SQS queue named `evic-<random>`, and removes both when it stops |
| Kafka | `--kafka <brokers> --topic <topic>` | Reads each partition from where it ends now. No consumer group, nothing created |
| NATS | `--nats <url> --subject '<subject>'` | Subscribes. Nothing created |
| RabbitMQ | `--rabbitmq <url> --exchange <exchange>` | Binds a queue of its own, which the broker deletes when evic disconnects |

In every case evic takes a *copy* of what is published. It never reads
from a queue or a consumer group your services use, so no consumer loses
a message to it.

evic listens to one bus at a time, and says so when asked for two:

<!-- learn -->
```sh
evic serve --kafka localhost:9092 --nats nats://localhost:4222 --topic orders 2>&1 | head -1
```

```
evic: --kafka was given with a bus or --nats: evic listens to one of them
```

### 2. Try one: NATS

NATS is the quickest bus to run. Start a server:

```sh
docker run --rm -p 4222:4222 nats
```

In a second terminal, point evic at it:

```sh
evic serve --nats nats://127.0.0.1:4222 --subject 'orders.>' --addr 127.0.0.1:4011
```

```
evic dev listening on http://127.0.0.1:4011 (nats adapter)
```

In a third, publish two messages. NATS's protocol is plain text, so `nc`
is enough: a bare JSON payload first, then a CloudEvent.

```sh
publish() {
  printf 'CONNECT {}\r\nPUB orders.placed %d\r\n%s\r\nPING\r\n' "${#1}" "$1" | nc -w 1 127.0.0.1 4222 > /dev/null
}
publish '{"orderId":"o-1","total":30}'
publish '{"specversion":"1.0","id":"o-2","type":"OrderPlaced","source":"shop","data":{"orderId":"o-2"}}'
curl -s http://127.0.0.1:4011/v1/events | jq -c '.events[] | {id, type, data}'
```

```json
{"id":"evic-1","type":"orders.placed","data":{"orderId":"o-1","total":30}}
{"id":"o-2","type":"OrderPlaced","data":{"orderId":"o-2"}}
```

The CloudEvent is read as one. The bare message has no envelope, so evic
reads it whole as the payload, gives it an id, and uses its **subject**
as its type. Kafka does the same with the topic, RabbitMQ with the
routing key and SNS with the topic's name.

`/v1/health` says which adapter is listening, and there is no
`/v1/ingest` any more: on a bus, the bus is the only way in.

```sh
curl -s http://127.0.0.1:4011/v1/health
```

```json
{"status":"ok","version":"dev","adapter":"nats","buffered":2}
```

### 3. Ready means ready

evic says it is listening only once an event published from that moment
on will be caught, and `/v1/health` answers `503` until then. On NATS,
Kafka and RabbitMQ that is when the broker has confirmed the
subscription. On EventBridge a new rule takes a moment to apply, so evic
publishes a probe event until one comes back through its own rule.

A test that waits for `"status": "ok"` therefore cannot miss the first
event.

### 4. When the connection is lost

By default a lost connection to NATS, Kafka or RabbitMQ ends the run.
That is deliberate: evic would rather stop than let "no failure event
was published" pass because it was not listening.

`--reconnect 30s` keeps it running and trying again for that long. What
was published while it was away was not heard (bar on Kafka, where it
reads on from where it stopped), and evic says so: an `absent` window
that covers the gap is refused with `503` and the code `gap` instead of
being answered `held: true`.

### 5. Credentials

evic reads the settings each bus's own tools read: the `AWS_*`
variables and the shared credentials file for EventBridge and SNS,
`KAFKA_USERNAME` and `KAFKA_PASSWORD`, `NATS_USER` and `NATS_PASSWORD`
or `NATS_TOKEN`, `RABBITMQ_USER` and `RABBITMQ_PASSWORD`. Nothing goes
on the command line where a process list would show it.

## Checkpoint

Each bus has its own error code for a mistake in its flags, so a script
can tell which one it made. Kafka needs to be told what to read:

<!-- learn -->
```sh
evic serve --kafka localhost:9092 --json 2>&1 | jq -r .code
```

```
E108
```

## Exercise

A CI job starts evic with `evic serve --nats "$NATS_URL"`, and the
variable is not set. What happens, and why is that better than starting
anyway?

<details>
<summary>Solution</summary>

```sh
evic serve --nats ""
```

```
evic: --nats was given an empty value: name what to listen on, or leave the flag out
  Check the command's flags with evic <command> --help. (E101: https://hungovercoders.github.io/evic/errors/#e101)
```

It exits `2`. Had it read the empty value as "no bus" it would have
listened for deliveries over HTTP, heard nothing, and every "no event
was published" assertion in the job would have passed.

</details>

## Going further

- The commands page has a section for each bus, with its settings and
  the permissions it needs: [EventBridge](../cli.md#listening-on-a-bus),
  [SNS](../cli.md#listening-on-an-sns-topic),
  [NATS](../cli.md#listening-on-nats),
  [Kafka](../cli.md#listening-on-kafka) and
  [RabbitMQ](../cli.md#listening-on-rabbitmq)
- [Reconnecting](../cli.md#reconnecting), and
  [gaps](../http-api.md#gaps-when-evic-was-not-listening) in the answers
