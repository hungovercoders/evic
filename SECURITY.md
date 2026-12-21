# Security policy

evic listens on a socket, holds the events it hears in memory and serves
them to whoever asks. Events can carry personal data, and with `--bus`
or `--sns` evic holds AWS credentials and creates resources in an AWS account. Bugs
in any of that are worth reporting.

## Reporting a vulnerability

**Please do not open a public issue.**

Use GitHub's private advisory form:
<https://github.com/hungovercoders/evic/security/advisories/new>

It lets you share details with the maintainer without the report being
public, and it becomes the advisory if a fix ships.

Useful things to include: the evic version (`evic version`), what you did,
what happened, and what an attacker gets out of it.

You should get an acknowledgement within a week. evic is maintained by one
person in their own time, so please read that as a genuine best effort
rather than a service-level commitment.

## Supported versions

Only the latest release gets security fixes. Fixes are not backported:
upgrade to the newest version to pick one up.

## Verifying a release

Every release is signed, and each archive ships an SBOM. Checking a
download before you trust it is documented in
[verifying a release](https://evic.sh/verifying/).

## Scope

In scope, and the areas most worth looking at:

- **A request that makes evic read or write somewhere it should not**, or
  crash, hang or exhaust memory: the `where` parser, the envelope reader
  and the ingest endpoint all take untrusted input.
- **AWS credentials** reaching anywhere but the `Authorization` and
  `X-Amz-Security-Token` headers of a request to the configured AWS
  endpoint: a log line, an error message, `/v1/health`, an event.
- **The EventBridge and SNS adapters** creating, changing or deleting
  anything but their own rule, queue and subscription (the first two
  named `evic-<a random suffix>`), leaving one behind after a clean
  stop, or writing a queue policy that lets anything but their own rule
  or the topic send to the queue.
- **The request signer** (`internal/broker/aws/sigv4.go`): it is
  evic's own code, not an SDK's.
- **The AsyncAPI reader** following a reference out of the contracts
  directory.
- **`evic init`** writing outside the directory it was given.
- **The release pipeline**, including anything that would let someone else
  produce an artefact that verifies as ours.

## Credentials

With `--bus` or `--sns`, evic reads AWS credentials from the environment or the
shared credentials file, keeps them in memory for the run and uses them
only to sign requests to EventBridge, SNS and SQS. It never writes, logs or
serves them. Some things follow from that, and are yours to arrange:

- **Give it its own narrow credentials**: the policy in
  [website/src/content/docs/cli.md](website/src/content/docs/cli.md#listening-on-a-bus) is all it needs, scoped
  to `evic-*` resources and one bus. It is a test tool; point it at a
  test account, not production.
- **Whoever can reach evic's address can read every event on the bus**
  that the pattern lets through, because the API has no authentication.
- **`AWS_ENDPOINT_URL` and `AWS_CA_BUNDLE` are trusted**: requests go
  where they say, signed, and the bundle's CA is believed. They are for
  an emulator on your own machine.
- A temporary queue holds a copy of each matching event, encrypted at
  rest as SQS does by default, until evic takes it; a leftover queue's
  messages expire after an hour.

Out of scope:

- **Use beyond what evic is for.** evic is provided under the MIT
  licence, as is and without warranty, and is a test tool: it is not
  supported for production.
- **The API has no authentication, by design.** evic is a test tool: it
  binds the loopback interface unless `--addr` says otherwise, and anyone
  who can reach the address can read every event held and deliver their
  own. Do not bind it to a public interface, and do not point production
  traffic at it. A web page is not "anyone who can reach the address":
  evic refuses a request from a page on another site, and on a loopback
  address one that asks for it by a name that is not this machine's, so
  getting past either is in scope.
- Events are held in memory, in plain text, until evic stops or they are
  pushed out of the buffer.
- Vulnerabilities in a dependency with no path to reaching evic. CI runs
  `govulncheck`, which reports only what the binary actually calls.
