# The payments example

"API command X caused event Y", end to end, with apic and evic:

| File | Is |
| --- | --- |
| `api/` | A small payments API. Settling or cancelling a payment publishes an event, a moment after it answers |
| `asyncapi/payments.yaml` | The contract for those events; evic validates each payload against it |
| `payments.http` | The API's requests, with step phrases |
| `events.http` | What `evic init --apic` wrote: requests against evic, with step phrases |
| `features/settlement.feature` | Scenarios that use both |

```sh
task test:integration
```

builds evic and the API, starts both on free ports and runs `apic test`
against them. It needs `apic` on PATH, or `APIC` set to its path.

To poke at it by hand, from the repository root:

```sh
task example                       # terminal 1: evic on 4010, the API on 4020
apic test -C examples/payments     # terminal 2
apic run create-payment settle-payment -C examples/payments --var amount=10 --var currency=GBP
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'
```

The API posts its events straight to evic's `POST /v1/ingest`
(`EVENTS_URL`). With an event bus in between, that call would be the bus's
own publish call and evic would listen on the bus instead; nothing in
`events.http` or the feature would change.
