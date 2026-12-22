# Cheat sheet

<!-- Generated from website/src/content/docs/cheatsheet.md by scripts/skilldocs (`task skill`); edit that page, not this file. -->

evic on one page: the commands, the questions you can ask it, and the
phrases a feature can use. Each line links to the page that says more.

## Commands

```sh
evic serve                                   # listen for POST /v1/ingest on 127.0.0.1:4010
evic serve --bus payments                    # listen on an EventBridge bus instead
evic serve --bus payments --pattern p.json   # only events matching an EventBridge event pattern
evic serve --sns arn:aws:sns:eu-west-2:123456789012:orders   # listen on an SNS topic instead
evic serve --nats nats://localhost:4222 --subject 'payments.>'   # listen on NATS subjects instead
evic serve --kafka localhost:9092 --topic payments   # read Kafka topics instead
evic serve --rabbitmq amqp://localhost --exchange payments   # bind a queue to RabbitMQ exchanges instead
evic serve --cloudflare-queue payments-evic   # pull a Cloudflare Queue of evic's own instead
evic serve --contracts ./asyncapi            # check each payload against its AsyncAPI 3 message
evic serve --addr 127.0.0.1:0 --json         # a free port; the first stderr line is {"listening": …}
evic serve --nats nats://localhost:4222 --reconnect 30s   # ride out a lost connection; gaps are reported
evic ui                                      # serve, with a screen: watch events arrive (needs a terminal)
evic demo                                    # try it with no setup: a made-up service publishes events to it
evic demo --ui                               # the same, on the screen
evic mock --contracts ./asyncapi             # stand in for a service: publish events made from its contracts
curl -d '{"type":"PaymentSettled","data":{"paymentId":"p-1"}}' http://127.0.0.1:4010/v1/mock   # ask the mock for one
evic check --contracts ./asyncapi            # what is wrong with the contracts, before anything runs
evic check --contracts ./asyncapi -C . --strict   # and with what the project's tests ask of evic; for CI
evic check --contracts ./asyncapi --format github   # findings as annotations on a pull request; sarif for code scanning
evic tail                                    # print events as JSON lines instead of keeping them
evic tail payments | jq 'select(.valid == false)'
evic tail --nats nats://localhost:4222       # every subject on a NATS server
evic tail --kafka localhost:9092 --topic payments   # a Kafka topic, from where it ends now
evic tail --rabbitmq amqp://localhost --exchange payments --routing-key 'payment.#'
evic init --apic                             # write events.http into an apic project
evic init --agents                           # the Agent Skills and .mcp.json, for AI agents
evic mcp                                     # the same questions, as tools for an AI agent
evic mcp install                             # register that server in the project's .mcp.json
evic mcp --http 127.0.0.1:4020               # the same tools over HTTP, at /mcp; --token off this machine
evic skill install                           # brief an AI agent on evic, in this project
evic version --json
```

Exit codes: `0` ok, `1` evic could not do what was asked, `2` usage.
`serve` and `tail` run until interrupted, then clean up and exit `0`.
With `--json` an error is one object on stderr with a stable `code`:
see [errors](https://evic.sh/errors/). More in [the commands](https://evic.sh/cli/).

## Asking what was heard

```sh
curl 'http://127.0.0.1:4010/v1/health'                                  # 200 once events will be caught
curl 'http://127.0.0.1:4010/v1/events'                                  # everything held, and a cursor
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'              # by type
curl 'http://127.0.0.1:4010/v1/events?where=data.paymentId:p-1'         # by any field; repeat to AND
curl 'http://127.0.0.1:4010/v1/events?since=<cursor>'                   # only what came after
curl 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=3s'     # watch: nothing should turn up
```

| In the answer | Means |
| --- | --- |
| `count` | How many matched; `0` is not an error |
| `cursor` | Pass as `since` to see only what is heard from now on |
| `events[].data` | The payload, whatever envelope carried it |
| `events[].valid` | `true`, `false` or `null` (no contract for the type); `errors` says why |
| `absent.held` | `true` when the window passed with no match |
| `gaps` | With `--reconnect`: when evic was not listening. An `absent` window over one is `503`, code `gap` |

A `where` path starts with `id`, `type`, `source`, `time` or `data`:
`data.customer.id:c-9`, `data.lines[0].sku:A1`. Values with a colon or
spaces go in the JSON body of `POST /v1/events/search`. More in
[the HTTP API](https://evic.sh/http-api/) and [the `where` syntax](https://evic.sh/where/).

## The pattern for a test

1. `GET /v1/events` and keep `cursor`.
2. Do the thing that should publish.
3. `GET /v1/events?since=<cursor>&type=…&where=…`, retrying until
   `count` is `1`: an event arrives a moment after the call that caused
   it. For "nothing is published", add `absent=3s` and expect
   `absent.held`.

## With apic

`evic init --apic` writes `events.http`, whose requests carry these
phrases for `apic test`:

```gherkin
Given I am watching for events
Then a PaymentSettled event is published for paymentId "{{paymentId}}"
And no PaymentFailed event is published for paymentId "{{paymentId}}"
When I list the events
```

`{field}` is a path beneath `data`. The first `Then` polls
(`# @retry 20 250ms`) and fails if the payload broke its contract; the
`no … event` phrase watches for three seconds. See
[examples/payments](https://github.com/hungovercoders/evic/tree/main/examples/payments).

## Listening on a bus

`--bus` needs `AWS_REGION` and credentials (`AWS_ACCESS_KEY_ID` and
`AWS_SECRET_ACCESS_KEY`, or static keys in the shared credentials file);
`AWS_ENDPOINT_URL` points it at an emulator. It creates a rule and a
queue named `evic-<random>` and removes them when it stops. The
permissions it needs are in [the commands](https://evic.sh/cli/#listening-on-a-bus).

`--sns` takes a topic's ARN and the same AWS settings. It subscribes a
queue named `evic-<random>` to the topic and removes both when it stops.
A message that is not a CloudEvent or an EventBridge event takes the
topic's name as its `type`. More in
[the commands](https://evic.sh/cli/#listening-on-an-sns-topic).

`--nats` subscribes and creates nothing. Credentials go in the address
(`nats://user:password@host`) or in `NATS_USER` and `NATS_PASSWORD`, or
`NATS_TOKEN`. A message that is not a CloudEvent takes its subject as
its `type`. More in [the commands](https://evic.sh/cli/#listening-on-nats).

`--kafka` reads each `--topic` from where it ends, with no consumer
group, and creates nothing. `tls://host:port` asks for TLS;
`KAFKA_USERNAME` and `KAFKA_PASSWORD` log in (`KAFKA_SASL_MECHANISM` for
SCRAM). A message that is not a CloudEvent takes its topic as its
`type`. More in [the commands](https://evic.sh/cli/#listening-on-kafka).

`--rabbitmq` binds a queue of evic's own to each `--exchange`, with each
`--routing-key` (`#` by default), and the broker deletes it when evic
stops. Credentials go in the address (`amqp://user:password@host/vhost`)
or in `RABBITMQ_USER` and `RABBITMQ_PASSWORD`; `amqps://` asks for TLS.
A message that is not a CloudEvent takes its routing key as its `type`.
More in [the commands](https://evic.sh/cli/#listening-on-rabbitmq).

`--cloudflare-queue` pulls a Cloudflare Queue, by name or ID, once a
second, and takes what it hears off the queue: give it a queue of its
own, set up with `wrangler queues consumer http add`. The account and a
token with Queues: Edit come from `CLOUDFLARE_ACCOUNT_ID` and
`CLOUDFLARE_API_TOKEN`. A message that is not a CloudEvent takes the
queue's name as its `type`.
More in [the commands](https://evic.sh/cli/#listening-on-a-cloudflare-queue).
