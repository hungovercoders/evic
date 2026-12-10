---
title: "Lesson 7: Assert on events from apic"
description: "Lesson 7: write events.http into an apic project with evic init --apic and run a feature that asserts an event was published and another was not."
---
**Goal.** Write a test, in plain sentences, that passes when an event
was published and another was not.

[apic](https://apic.sh/) runs `.http` files and Gherkin features from
the command line. evic's API is plain HTTP, so apic can ask it like any
other; `evic init --apic` writes the requests for you.

## You will need

- `evic demo` running ([lesson 1](01-what-is-evic.md))
- apic installed (`apic version`); [apic.sh](https://apic.sh/) has the
  installers

## Steps

### 1. Write events.http

<!-- learn -->
```sh
mkdir -p shop
evic init --apic -C shop --force
```

```
wrote shop/events.http
next: evic serve, then apic test (apic test --steps lists the phrases)
```

(`--force` only so the lesson can be run twice; without it evic leaves an
existing file alone.) The file is four requests against evic, and it is
yours to edit:

<!-- learn -->
```sh
apic list -C shop
```

```
ID                   METHOD  URL                                         FILE            DESCRIPTION                                                       PHRASES
events-watch         GET     {{evicUrl}}/v1/events                       events.http:17  Start watching: events heard before this are ignored from now on  I am watching for events
event-published      POST    {{evicUrl}}/v1/events/search                events.http:26  An event was published: polls until it arrives                    a {type} event is published for {field} {value}
event-not-published  POST    {{evicUrl}}/v1/events/search                events.http:40  No event was published: watches for three seconds                 no {type} event is published for {field} {value}
events-heard         GET     {{evicUrl}}/v1/events?since={{evicCursor}}  events.http:54  Every event heard since watching began                            I list the events

4 requests in 1 file · apic describe <id> · apic run <id> · apic ui
```

### 2. Read one request

Everything from the earlier lessons is here. This is `event-published`:

```http
### An event was published: polls until it arrives
# @name event-published
# @step a {type} event is published for {field} {value}
# @retry 20 250ms
# @assert status == 200
# @assert body.$.count >= 1
# @assert body.$.events[0].valid != false
POST {{evicUrl}}/v1/events/search
Content-Type: application/json

{
  "type": "{{type}}",
  "where": ["data.{{field}}:{{value}}"],
  "since": "{{evicCursor}}"
}
```

`type` and `where` pick the event ([lesson 3](03-asking.md)). `since`
is the cursor that `events-watch` captured. `# @retry` asks again every
quarter of a second, because an event takes a moment to arrive. The last
assertion fails the step if the event breaks its contract
([lesson 5](05-contracts.md)). And `# @step` is the sentence a feature
uses to run it.

Its sibling, `event-not-published`, is the same question with
`"absent": "3s"` ([lesson 4](04-absent.md)) and no retry.

### 3. Run a request on its own

<!-- learn -->
```sh
apic run event-published -C shop --var type=PaymentSettled --var field=paymentId --var value=p-1000 | tail -3
```

```
✓ status == 200
✓ body.$.count >= 1
✓ body.$.events[0].valid != false
```

### 4. Say it in a feature

<!-- learn -->
```sh
mkdir -p shop/features
cat > shop/features/payments.feature <<'GHERKIN'
Feature: The demo's payments

  Scenario: The first payment settles
    Then a PaymentSettled event is published for paymentId "p-1000"
    And the response body "$.events[0].data.currency" is "GBP"

  Scenario: Nothing fails
    Then no PaymentFailed event is published for paymentId "p-1000"
GHERKIN
apic test -C shop | tail -3
```

```
2 scenarios (2 passed)
3 steps (3 passed)
3.007714341s
```

The second scenario took three seconds: that is the `absent` window,
watching for a failure that never came.

### 5. In a real project

Against the demo there is no action to take, so the scenarios above ask
about events evic already holds. In your own project the feature has
three beats: mark the moment, act, assert.

```gherkin
Background:
  Given I am watching for events

Scenario: Settling a payment publishes PaymentSettled
  Given a payment of 25.50 GBP is taken
  When the payment is settled
  Then a PaymentSettled event is published for paymentId "{{paymentId}}"
  And no PaymentFailed event is published for paymentId "{{paymentId}}"
```

`I am watching for events` captures the cursor. The two middle steps are
requests to your own API, in your own `.http` file, each with a `# @step`
of its own. `examples/payments` in evic's repository is this, whole and
runnable.

## Checkpoint

<!-- learn -->
```sh
apic test -C shop | grep scenarios
```

```
2 scenarios (2 passed)
```

## Exercise

Add a scenario that asserts the refund of `p-1000` was published, and
that its reason was "the customer asked".

<details>
<summary>Solution</summary>

```gherkin
  Scenario: The first payment is refunded
    Then a PaymentRefunded event is published for paymentId "p-1000"
    And the response body "$.events[0].data.reason" is "the customer asked"
```

The step after an event step reads the same response, so any field of
the event can be asserted on with apic's own `the response body` phrase.

</details>

## Going further

- [The cookbook](../cookbook.md) has recipes for the common shapes of
  test
- apic's own course, [From zero to apic](https://apic.sh/learn/),
  teaches `.http` files, captures and features from the start
- evic needs none of this: [the HTTP API](../http-api.md) is the only
  contract, and any test framework that can make a request can use it
