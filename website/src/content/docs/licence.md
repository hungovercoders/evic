---
title: "Licence"
description: "evic is MIT licensed; what that lets you do, and the licences of the modules it ships with."
---
evic is released under the **MIT Licence**. The full text lives in
[`LICENSE`](https://github.com/hungovercoders/evic/blob/main/LICENSE) in the
repository, and a copy ships inside every release archive and package and in
the container image.

In short: use it, change it, ship it inside your own products, commercial or
not. Keep the copyright notice with any substantial copy of the source, and
understand that it comes with no warranty: evic is provided as is, and the
authors are not liable for any claim or damages arising from its use.

## Third-party code

evic is a single static binary, so the Go standard library and runtime and the
open source modules it is built from travel inside it. Each keeps its own
licence, and all of them are permissive:

| Licence | What |
|---|---|
| BSD-3-Clause | Go itself, `golang.org/x/term`, `golang.org/x/sys` and `spf13/pflag` |
| MIT | `google/jsonschema-go` |
| Apache-2.0 | `spf13/cobra` and `inconshreveable/mousetrap` (cobra's, in the Windows builds) |
| MIT and Apache-2.0 | `gopkg.in/yaml.v3` (the parts ported from libyaml are MIT, the rest Apache-2.0) |

Nothing here is copyleft, so none of it reaches your use of evic or your own
code. The adapters for EventBridge, SNS, NATS, Kafka, RabbitMQ and Cloudflare Queues add nothing
to the list: each speaks its bus's protocol with code of evic's own, in place
of an SDK.

`THIRD_PARTY_NOTICES.md` reproduces each licence in full, along with the
`NOTICE` and `PATENTS` files some modules ship, and links each module's exact
source on the Go module proxy. Every release archive and package contains it,
and the container image has it in `/usr/share/doc/evic` beside `LICENSE` and
`CA-CERTIFICATES.md`. The image's CA bundle is Mozilla's certificate store
(MPL-2.0) as Alpine packages it: data beside evic, not linked into it, and
that file names the package and its source. Regenerate the notices from a
checkout at any time:

```sh
task notices
```

The generator walks the module set for **every** released platform, so the
notices are complete whichever archive you downloaded.

## This site

The headings and the code on this site are set in IBM Plex Mono, © IBM
Corp., under the
[SIL Open Font License 1.1](https://openfontlicense.org/open-font-license-official-text/).
The font files are served from this site, and evic itself ships none of
them.
