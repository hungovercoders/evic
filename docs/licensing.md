# Licensing

- evic is MIT (`LICENSE`, root). Keep it there: CI's `licences` job fails
  without it, and goreleaser ships it in every archive.
- `task notices` (`scripts/notices.sh`) regenerates
  `THIRD_PARTY_NOTICES.md`, which is generated rather than committed (it is
  in `.gitignore`); goreleaser runs it before packaging. It starts with Go
  itself (the standard library and runtime are in every binary, under Go's
  BSD licence) and gives every module the URL of its exact source on the
  module proxy. CI's `licences` job checks both.
- The generator unions the module set across every released GOOS/GOARCH,
  not just the host: cobra pulls in `mousetrap` on Windows only. It also
  reproduces each module's `NOTICE` (required by Apache-2.0 4(d)) and
  `PATENTS` files, and exits non-zero if a module has no licence file at
  all.
- Keep new dependencies permissive (MIT, BSD, Apache-2.0). Anything
  reciprocal — GPL or LGPL — would change evic's own terms, so it is off
  the table for a statically linked binary. Today the binary holds cobra
  and pflag, `google/jsonschema-go`, `yaml.v3`, and `golang.org/x/term`
  with `golang.org/x/sys` beneath it (BSD-3-Clause, the Go project's),
  which `evic ui` needs for raw mode and the terminal's size.
- The EventBridge and SNS adapters add nothing to that list: they sign
  their own requests and speak AWS's protocols with the standard library,
  written from AWS's documentation. An AWS SDK would be Apache-2.0 and
  allowed, but is some fifteen modules whose notices would ship.
- The rule is about what ships: the binary and the archives. The example
  API under `examples/` uses the standard library only and is not
  distributed.
- The AWS Emulator is a test-time tool beside evic, never part of it.
  `examples/payments/emulator/Dockerfile` and the integration job download
  AWS's package from AWS when they run; no emulator file is in this
  repository, the binary or an archive. Its source is CC0 1.0, bar a
  `vendor/` directory under Apache-2.0, so using it puts nothing on evic.
- Write the AsyncAPI reader style of code from the spec, not by copying
  from another project; the tree carries no third-party source files and
  should stay that way.

The container image carries one thing the binary does not: Mozilla's CA
certificate store, under MPL-2.0, as Alpine packages it. It is data
beside evic, not linked into it, and the image's
`/usr/share/doc/evic/CA-CERTIFICATES.md` names the package and the
licence.

The documentation site's npm packages (`website/package.json`) build the
site and are not in the binary or any release artefact, so the notices
do not list them. Keep them permissive all the same. The one exception
is sharp's prebuilt libvips binaries (`@img/sharp-libvips-*`, LGPL-3.0),
which Astro runs to optimise images during the build: they are accepted
by name under `allow-dependencies-licenses` in
`.github/dependency-review-config.yml`.
