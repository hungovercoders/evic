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
  and pflag, `google/jsonschema-go` and `yaml.v3`.
- The rule is about what ships: the binary and the archives. The example
  API under `examples/` uses the standard library only and is not
  distributed.
- Write the AsyncAPI reader style of code from the spec, not by copying
  from another project; the tree carries no third-party source files and
  should stay that way.
