---
title: "Lesson 1: What evic is, and a first look"
description: "Lesson 1: install evic, start the demo and ask it which events were published."
---
**Goal.** Say what evic is for, install it, and ask a running evic which
events it heard.

## The problem

A service that publishes events is hard to test from the outside. You
call its API and get a `200`, but the thing you care about happened
somewhere else: an event went onto a bus, or it did not. To see it you
need a subscriber, somewhere to keep what it received, and a way for a
test to ask. Most teams write that three times, once per bus.

evic is that subscriber, written once. It listens, keeps what it heard in
memory, and answers questions over plain HTTP, so a test in any language
can say "that command caused this event".

## You will need

- `curl` and `jq`. evic itself is installed in step 1.

## Steps

### 1. Install evic

With Homebrew, on macOS or Linux:

```sh
brew install hungovercoders/tap/evic
```

Without it, the installer script puts the release's binary on your
`PATH`:

```sh
curl -fsSL https://raw.githubusercontent.com/hungovercoders/evic/main/install.sh | sh
```

Or, with Go 1.26 or later, build it from source:

```sh
go install github.com/hungovercoders/evic/cmd/evic@latest
```

[Getting started](../getting-started.md#install) has the rest: Windows,
the deb, rpm and apk packages, the container image and GitHub Actions.
Whichever you used, it answers:

<!-- learn -->
```sh
evic version
```

```
evic dev
```

### 2. Start the demo

`evic demo` is evic with something to hear: a made-up payments service
that delivers an event to it every second and a half. Start it in one
terminal and leave it running; every lesson but two uses it.

```sh
evic demo
```

```
evic dev listening on http://127.0.0.1:4010 (webhook adapter)
validating: PaymentFailed, PaymentRefunded, PaymentRequested, PaymentSettled
demo: a made-up payments service publishes an event every 1.5s. In another terminal:
  curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'
  curl 'http://127.0.0.1:4010/v1/events?where=data.paymentId:p-1000'
  curl 'http://127.0.0.1:4010/v1/events?type=PaymentFailed&absent=3s'
2026-12-10T20:33:36Z  PaymentRequested  demo-1 · valid
2026-12-10T20:33:37Z  PaymentSettled  demo-2 · valid
2026-12-10T20:33:39Z  ReceiptEmailed  demo-3
```

Each line after the banner is an event evic heard: when, its type, its
id, and whether its payload matches its contract (lesson 5).

### 3. Ask whether evic is listening

In a second terminal:

<!-- learn -->
```sh
curl -s http://127.0.0.1:4010/v1/health
```

```json
{"status":"ok","version":"dev","adapter":"webhook","buffered":8}
```

`status` is `ok` once events published from now on will be caught, and
`buffered` is how many evic holds. A test waits for this before it does
anything.

### 4. Ask what was published

The first payment the demo makes has the id `p-1000`. Ask for the event
that says it settled:

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1000' | jq .
```

```json
{
  "count": 1,
  "cursor": "dnhc8ag28ebiqrsxmy.8",
  "events": [
    {
      "id": "demo-2",
      "type": "PaymentSettled",
      "source": "demo-payments",
      "time": "2026-12-10T20:33:37Z",
      "data": {
        "amount": 12.5,
        "currency": "GBP",
        "paymentId": "p-1000"
      },
      "valid": true,
      "errors": []
    }
  ]
}
```

That is the whole idea. `count` is how many events matched, `events` is
the matches, oldest first, and each event has the same six fields
whatever bus it came from: `id`, `type`, `source`, `time`, `data` (the
payload) and `valid`.

## Checkpoint

<!-- learn -->
```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=PaymentSettled&where=data.paymentId:p-1000' | jq .count
```

```
1
```

## Exercise

The demo also publishes a `ReceiptEmailed` event for `p-1000`. Find out
who the receipt went to.

<details>
<summary>Solution</summary>

```sh
curl -s 'http://127.0.0.1:4010/v1/events?type=ReceiptEmailed&where=data.paymentId:p-1000' | jq -r '.events[0].data.to'
```

```
customer@example.com
```

The payload is under `data`, whatever the event's envelope looked like on
the way in.

</details>

## Going further

- [Getting started](../getting-started.md), the same ground in one page
- [`evic demo`](../cli.md#evic-demo), for everything the demo publishes
- [The HTTP API](../http-api.md), the contract every lesson leans on
