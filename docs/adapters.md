# The adapters

How each bus is listened to, and what happens when a connection ends.
The interface they share, and how to add one, are in
[architecture.md](architecture.md#the-adapter-interface).

## The EventBridge adapter

`evic serve --bus <name>` and `evic tail <bus>` select it
(`cli/listen.go`); [cli.md](../website/src/content/docs/cli.md#listening-on-a-bus) has what a user
sees, the settings it reads and the permissions it needs.

- **No SDK.** `internal/broker/aws` is shared with the SNS adapter:
  `client.go` speaks AWS's JSON and query protocols, `sigv4.go` signs,
  `sqs.go` has the queue calls and `config.go` resolves the standard
  `AWS_*` names and the shared files, all written from AWS's
  documentation. The adapter adds the EventBridge calls and is written
  against the `api` interface in its `client.go`, which its tests fake.
- **Open** is `PutRule`, `CreateQueue` (with the policy that lets the
  rule send to it), `GetQueueAttributes`, `PutTargets`, then the probe.
  A rule is not live the moment AWS accepts it, so Open publishes a probe
  event to the bus and looks for it in the queue, each second, until one
  arrives. A caller's `--pattern` is wrapped as `{"$or": [pattern,
  probe]}` so the probe travels the same rule and target real events do.
- **Receive** long-polls for twenty seconds, deletes what it took, and
  drops probes: the one time an adapter looks at a body, and only for
  this run's random token. A failed poll is retried; three in a row end
  the run. An event whose delete failed is still handed on (the queue
  will hand it over again, so it is heard twice, not lost), and three
  failed deletes in a row end the run.
- **Close** removes the target, the rule and the queue, each whatever
  became of the one before, counting "not there" as removed. Open records
  the rule and the target before the call that creates them, so a call
  whose answer was lost is still cleaned up, and runs Close itself when
  it fails. The queue is known only by the URL `CreateQueue` answers
  with: one whose answer was lost is left, empty, named `evic-…`.
- Names are `evic-<8 hex>`, new each run: SQS refuses a queue name for a
  minute after one is deleted.

## The SNS adapter

`evic serve --sns <topic-arn>` and the same on `tail` and `ui` select
it; [cli.md](../website/src/content/docs/cli.md#listening-on-an-sns-topic)
has what a user sees and the permissions it needs.

- **Open** is `CreateQueue` (with the policy that lets the topic send to
  it; a FIFO queue for a FIFO topic), `GetQueueAttributes`, then
  `Subscribe` with `RawMessageDelivery`. SNS speaks the query protocol:
  a form out, XML back.
- **No probe.** A message published to a topic reaches every subscriber,
  so Open cannot prove delivery as the EventBridge adapter does. It
  returns when SNS accepts the subscription.
- **Receive** long-polls, deletes what it took, and hands the body on
  with the message's attributes lower-cased, so a binary-mode
  CloudEvent's `ce-` attributes are read by `envelope`. It sets
  `broker.AttrSubject` to the topic's name, which is the type of a
  message with no envelope. A failed poll is retried; three end the run,
  and a failed delete is treated as the EventBridge adapter treats it.
- **Close** unsubscribes and deletes the queue, counting "not there" as
  removed. After a `Subscribe` whose answer was lost, Close subscribes
  again, which answers with the subscription there is, and removes it.
- **One account.** The queue's policy is written before the queue
  exists, from the topic's ARN, so it assumes the topic is in the
  account the credentials belong to. A topic in another account has not
  been tried.
- `scripts/integration` runs it against the AWS Emulator, on a standard
  topic and a FIFO one: a CloudEvent in each mode and a bare message
  are heard, and the subscription and queue are gone afterwards. It has
  not been run against AWS itself.

## The NATS adapter

`evic serve --nats <url>`, and the same on `tail` and `ui`, select it;
[cli.md](../website/src/content/docs/cli.md#listening-on-nats) has what a
user sees.

- **No client library.** `nats.go` speaks the text protocol from NATS's
  documentation: `INFO`, `CONNECT`, `SUB`, `PING`/`PONG`, `MSG`, `HMSG`
  and `-ERR`. Core NATS only: no JetStream, no NKey or JWT signing.
- **Open** dials, reads `INFO`, upgrades to TLS when the address or the
  server asks, then sends `CONNECT`, a `SUB` per subject and a `PING` in
  one write. The server answers in order, so the `PONG` is the proof the
  subscriptions are in place. Any `-ERR` before it, a refused login or
  subscription, fails Open.
- **Receive** hands over what a reader goroutine has queued, up to a
  hundred at a time. The connection ending is fatal to the adapter: a
  test must not pass because evic missed the event, so the run ends
  unless `--reconnect` was given (see [Reconnecting](#reconnecting)).
- **Close** closes the connection. Nothing was created, so nothing is
  left behind.
- The adapter sets `broker.AttrSubject` on every message, after the
  headers so none can forge it. That is how `envelope.Read` names a
  message with no envelope: its type is its subject.

## The Kafka adapter

`evic serve --kafka <brokers> --topic <topic>` and the same on
`tail` and `ui` select it;
[cli.md](../website/src/content/docs/cli.md#listening-on-kafka) has what
a user sees.

- **No client library.** `wire.go` is the framing and the types;
  `kafka.go` makes five requests, each pinned in `versions` at the oldest
  version that carries what evic needs and that a 4.x broker still
  takes: ApiVersions 0, Metadata 4, ListOffsets 1, Fetch 4, and
  SaslHandshake 1 with SaslAuthenticate 0. None is a flexible version,
  so there are no tagged fields to read. Raising one means reading its
  schema in Kafka's protocol guide again, field by field.
- **No consumer group.** evic is a spy, not a consumer: it must see
  every message and must not take one from the service's own
  consumers, so it reads partitions directly and commits nothing.
- **Open** asks the first seed broker that answers for the topics'
  metadata, connects to each partition leader at the address it
  advertises, asks each for where its partitions end (ListOffsets with
  -1) and starts one goroutine per leader. A message produced after
  Open returns has an offset at or past those, so it is caught.
- **Receive** hands over what the readers have queued. Each reader
  long-polls its broker with one Fetch for all its partitions. Any
  error is fatal to the adapter, a moved leader included: it refreshes
  no metadata. What a fetch read before the error is still handed
  over, because the offsets have moved past it.
- **Position** is where a closed adapter stopped: each partition's next
  offset, and the messages read and not yet received. `Options.Resume`
  starts another adapter there, which is how `--reconnect` loses
  nothing on Kafka. A position can be used more than once: a failed
  attempt to reconnect does not use it up.
- **Records** (`records.go`) are the 0.11 batch format. A batch is
  returned whole even when it starts before the offset asked for, so
  records below the partition's offset are dropped; control batches are
  passed over; a batch cut short by the fetch's size is left for the
  next one. gzip is the standard library's; `snappy.go` and `lz4.go`
  are decoders written from the formats' descriptions, snappy in both
  the bare block and the framing Kafka's Java client wraps it in. zstd
  would need a decoder of its own and is refused by name.
- **SASL** (`sasl.go`) is PLAIN and SCRAM from RFC 5802, which checks
  the broker's proof as well as giving evic's.
- The adapter sets `broker.AttrSubject` to the topic on every message,
  after the headers, and `envelope.Read` reads `ce_` headers as it does
  `ce-`: Kafka's binding of CloudEvents spells them that way.
- It has been run against Apache Kafka 4.1 by hand (every compression,
  PLAIN and both SCRAMs, TLS); CI runs it against `kafkatest` only.

## The RabbitMQ adapter

`evic serve --rabbitmq <url> --exchange <exchange>` and the same on
`tail` and `ui` select it;
[cli.md](../website/src/content/docs/cli.md#listening-on-rabbitmq) has
what a user sees.

- **Its own client.** `wire.go` is AMQP 0-9-1's framing, the methods
  evic sends and reads, and field tables; `rabbitmq.go` logs in with
  `PLAIN`, opens one channel, then declares, binds and consumes.
- **A queue of its own**, declared with no name, exclusive and
  auto-delete, and consumed without acknowledgements. Reading a queue a
  service owns would take its messages, so there is no flag for it.
  `Close` says `connection.close` and hangs up; the broker deletes the
  queue with the connection.
- **Open returns once `basic.consume-ok` arrives**, after every bind.
  The broker says no by closing the channel or connection with a reason,
  and that text is the error; the `authentication_failure_close`
  capability makes it say why a login failed, not just hang up.
- **Heartbeats** at the broker's interval, capped at thirty seconds;
  two intervals of silence is a dead connection.
- **No reconnect of its own.** The connection ending, the broker
  closing it and `basic.cancel` (the queue was deleted) are all fatal
  to the adapter: E203, unless `--reconnect` was given.
- Headers are copied as text (a nested table or array is left out), and
  `broker.AttrSubject` is the routing key, or the exchange when there is
  none. `envelope.Read` reads `cloudevents:` and `cloudevents_` headers
  as it does `ce-`: the AMQP binding of CloudEvents spells them so.
- It has been run against RabbitMQ 3.12 by hand (every exchange type, a
  virtual host, TLS, a body in several frames, an idle connection); CI
  runs it against `rabbitmqtest` only.

## The Cloudflare Queues adapter

`evic serve --cloudflare-queue <queue>` and the same on `tail` and `ui`
select it;
[cli.md](../website/src/content/docs/cli.md#listening-on-a-cloudflare-queue)
has what a user sees.

- **Four HTTPS calls**, in `cloudflare.go`, written from the API
  reference: list queues (to find one by name), describe one (by ID),
  `messages/pull` and `messages/ack`. The token is a bearer token from
  the environment; a redirect is not followed, an answer over 32 MiB is
  not read, and the queue's ID is checked before it goes in a path.
- **It consumes.** There is no way to read a queue and leave it as it
  was: `messages/peek` does not lease, but it only ever shows the head
  of the queue, so it cannot say what arrived. The adapter therefore
  pulls and acknowledges, implements `broker.Cautioner` to say so, and
  `Open` refuses any queue without an `http_pull` consumer. It never
  adds one: a queue has one kind of consumer, and adding it would take
  the queue from a Worker.
- **Open creates nothing**, so `Close` removes nothing.
- **Short polling.** The API answers an empty queue at once, so
  `Receive` waits a second between pulls. A failed pull is retried
  after a second; three in a row, three failed acknowledgements, or a
  4xx other than 408 and 429 end the adapter (E203). It is not
  reconnectable.
- Bodies sent as `json` or `bytes` arrive in base64 and are decoded;
  `text` is as sent; `v8` is passed on undecoded, so it is a string of
  base64 under `data`. A message's metadata becomes attributes, and
  `broker.AttrSubject` is the queue's name.
- There is no emulator of the pull API (Wrangler simulates queues for
  Workers only), so the tests, and CI, run against `cloudflaretest`, a
  stand-in written from the reference. It has not been run against a
  real queue.

## Reconnecting

An adapter never reconnects: one that has stopped is closed and another
is opened in its place, by `follow` and `reopen` in
`internal/cli/listen.go`, and only when `--reconnect` gave them a length
of time to try in. That keeps every adapter single-use, and puts the one
rule that matters in one place: evic must not answer "nothing was
published" about a stretch it was not listening in.

- `store.Lost` opens a gap when the connection ends, and wakes every
  waiting `absent` request, which the server answers `503 gap`.
  `Server.Away` turns `/v1/health` to `503 reconnecting`.
- `reopen` closes the old adapter and opens a new one from the same
  flags, waiting 250 ms and doubling up to five seconds between
  attempts. A Kafka adapter is given the old one's `Position`.
- `store.Recovered` closes the gap and moves the sequence on, so a
  cursor taken from then on is past it; `store.Resumed` forgets the gap
  instead, when the new adapter took up where the old one stopped.
- A gap is kept by the sequence number it fell after, not by time: it
  covers a query whose `since` is at or before that number. Gaps are
  never dropped, unlike events.
