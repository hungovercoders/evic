# The payments example

"API command X caused event Y", end to end, with apic and evic:

| File | Is |
| --- | --- |
| `api/` | A small payments API. Settling or cancelling a payment publishes an event to an EventBridge bus with `PutEvents`, a moment after it answers |
| `asyncapi/payments.yaml` | The contract for those events; evic validates each payload against it |
| `payments.http` | The API's requests, with step phrases |
| `events.http` | What `evic init --apic` wrote: requests against evic, with step phrases |
| `features/settlement.feature` | Scenarios that use both |
| `mock.http`, `features/mock.feature` | The same idea with no API and no bus: `evic mock` publishes events made from the contract |
| `compose.yaml`, `emulator/` | The [AWS Emulator](https://docs.aws.amazon.com/emulator/latest/userguide/), standing in for an AWS account |

```sh
task test:integration
```

starts the emulator, builds evic and the API, starts the API publishing
to the bus `payments` and evic listening on it, and runs `apic test`
against them, then runs the mock's scenarios against `evic mock`. It
needs `apic` on PATH (or `APIC` set to its path), and either Docker or
`aws-emulator` on PATH.

Nothing in `events.http` or the feature knows there is a bus: the API
puts events on it, evic takes them off it, and the tests ask evic.

## Without the API

`evic mock` stands in for the API, so the scenarios tagged `@mock` need
neither it nor the emulator:

```sh
evic mock --contracts examples/payments/asyncapi --every 0    # terminal 1: publishes only when asked
apic test -C examples/payments --tags @mock                   # terminal 2
```

`mock.http` asks the mock for an event (`POST /v1/mock`), and the steps
from `events.http` find it as they would the API's. The payloads come
from the `examples` in `asyncapi/payments.yaml`; without them the mock
builds one from the schema, which cannot follow `paymentId`'s pattern,
and says so when it starts.

## By hand

From the repository root, the emulator first:

```sh
mkdir -p ~/.aws/emulator
EMULATOR_UID=$(id -u) EMULATOR_GID=$(id -g) docker compose -f examples/payments/compose.yaml up --build
```

It serves HTTPS on `127.0.0.1:9297` with a CA of its own, wants requests
signed with keys it makes up each run, and writes all of that to
`~/.aws/emulator/9297/` in the AWS CLI's file format. Point the API and
evic at those files, in each terminal that runs one:

```sh
export AWS_CONFIG_FILE=~/.aws/emulator/9297/config
export AWS_SHARED_CREDENTIALS_FILE=~/.aws/emulator/9297/emulator_credentials
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN AWS_PROFILE AWS_CA_BUNDLE

go run ./examples/payments/api                                              # terminal 2: creates the bus, serves on 4020
evic serve --bus payments --contracts examples/payments/asyncapi            # terminal 3: on 4010, once its rule is live
apic test -C examples/payments --tags "~@mock"                              # terminal 4
apic run create-payment settle-payment -C examples/payments --var amount=10 --var currency=GBP
curl 'http://127.0.0.1:4010/v1/events?type=PaymentSettled'
evic tail payments --addr 127.0.0.1:4011                                    # or watch the bus go by
```

Start the API before evic: it creates the bus, as the example's
infrastructure would have. Against a real AWS account, leave the two
files out, give both your own credentials and region, and nothing else
changes.

The emulator is AWS's, downloaded from AWS when the image is built, and
is not part of evic. It collects usage telemetry unless told not to; the
compose file tells it not to (`-t off`).
