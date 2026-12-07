# Security policy

evic listens on a socket, holds the events it hears in memory and serves
them to whoever asks. Events can carry personal data, and a later version
will hold cloud credentials to listen on a bus. Bugs in any of that are
worth reporting.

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

## Scope

In scope, and the areas most worth looking at:

- **A request that makes evic read or write somewhere it should not**, or
  crash, hang or exhaust memory: the `where` parser, the envelope reader
  and the ingest endpoint all take untrusted input.
- **The AsyncAPI reader** following a reference out of the contracts
  directory.
- **`evic init`** writing outside the directory it was given.
- **The release pipeline**, including anything that would let someone else
  produce an artefact that verifies as ours.

Out of scope:

- **The API has no authentication, by design.** evic is a test tool: it
  binds the loopback interface unless `--addr` says otherwise, and anyone
  who can reach the address can read every event held and deliver their
  own. Do not bind it to a public interface, and do not point production
  traffic at it.
- Events are held in memory, in plain text, until evic stops or they are
  pushed out of the buffer.
- Vulnerabilities in a dependency with no path to reaching evic. CI runs
  `govulncheck`, which reports only what the binary actually calls.
