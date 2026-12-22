# Releasing

The pipeline is apic's; apic's `docs/releasing.md` has the reason for
each choice. The goreleaser job refuses a tag
whose commit is not on `main`, builds without the Go cache, and runs an
exact goreleaser version that is moved by hand, in `release.yml` and in
`ci.yml`'s snapshot job together.

Before the first release, once: add the `HOMEBREW_TAP_GITHUB_TOKEN`
repository secret (a fine-grained token with contents write on
`hungovercoders/homebrew-tap` only; `release.yml` stops without it), and
after it, make the `ghcr.io/hungovercoders/evic` package public. The
MCP registry cannot list a private image, so the first stable release's
`mcp-registry` job fails until it is: re-run that job once it is public.

## Cutting a release

Merging the release pull request is the release.

1. In `CHANGELOG.md`, rename `## Unreleased` to `## 0.1.0 - 2027-01-15`
   (the version and the date) and add a fresh, empty `## Unreleased` above
   it. Touch nothing else: the site's changelog page and the examples
   that name a release follow `website/released-version`, which still
   names the last one, so the site does not name a version before its
   archives exist. Open that as a pull request and merge it.
2. The push to `main` runs `release.yml`'s `tag` job. It reads the
   newest dated section (`scripts/notes.sh --latest`), and when no tag
   has that version it tags the commit that dated the section
   (`scripts/notes.sh --dated-at`) and starts the workflow again on the
   tag. A push that only adds lines under Unreleased finds the tag there,
   or no dated section at all, and stops. A section must not be dated
   until it is meant to go out: the next push to `main` that touches
   `CHANGELOG.md` releases it.
3. On the tag, the `goreleaser` job takes the version's section of
   `CHANGELOG.md` as the release notes (`task notes -- 0.1.0` prints it,
   and fails when it is empty), then runs goreleaser. It asks with
   `scripts/notes.sh --release`, which also refuses a tag whose section
   is not the changelog's newest, has no date, or is lower than a
   version already tagged. The `tag` job asks the same before it tags.
4. Once the release is published, the `docs` job records it in
   `website/released-version`, regenerates the site's changelog page and
   the examples that name a release (`V=0.1.0` in the install page, the
   commands in the verifying page, `version:` in `setup-evic/README.md`)
   with `go run ./scripts/changelogdocs -publish <tag>`, and commits the
   result to `main`. If its push fails, run that command on `main` and
   commit what it changes. A prerelease skips this job, so the site
   stays on the last stable release.

A prerelease is cut the same way, with `## 0.1.0-rc.1 - 2027-01-10` as
the heading; for the release after it, rename that heading to the stable
version and its date. A version tag pushed by hand
(`git tag v0.1.0 && git push origin v0.1.0`) still releases, and running
the workflow by hand on `main` retries a tagging that failed.

## What a release contains

- `evic_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows) for Linux, macOS
  and Windows on amd64 and arm64, each holding the binary, `README.md`,
  `LICENSE`, `THIRD_PARTY_NOTICES.md`, shell completions and the man
  pages. **The archive
  names are a contract**: `install.sh` and `install.ps1` build them from
  the version, the OS and the architecture.
- `checksums.txt`, naming every archive with its SHA-256, and
  `checksums.txt.sigstore.json`, its keyless cosign signature as a
  Sigstore bundle (the signature, the certificate and the transparency
  log's proof in one file, which is what cosign 3 writes). The site's
  `verifying.md` is how a user checks it. One signature covers the release:
  verify it, then verify an archive against the file it vouches for. The
  certificate's identity is `release.yml` at the tag's ref, which is why a
  release is always built from a tag and never from `main`.
- One SPDX SBOM per archive.
- `evic_<version>_linux_<arch>.deb`, `.rpm` and `.apk`, with the man
  pages and completions, attached to the release and covered by
  `checksums.txt`. There is no package repository.
- `ghcr.io/hungovercoders/evic`: the binary on scratch with a CA bundle
  and the licences, for amd64 and arm64, signed like the checksums. It
  runs as `nobody` and its default command listens on `0.0.0.0:4010`
  (see `Dockerfile`). The job runs it once published.
- The image is also what the MCP registry
  (registry.modelcontextprotocol.io) lists for `evic mcp`, as
  `io.github.hungovercoders/evic`. `server.json` at the root is the
  listing with its version at `0.0.0`; the `mcp-registry` job in
  `release.yml` runs after the release, for a stable tag only, sets the
  tag's version and the image tag with `jq`, logs in with
  `mcp-publisher login github-oidc` (so `id-token: write`; the namespace
  comes from the repository's owner) and publishes. The registry fetches
  the image, so the package must be public by then, and checks its
  `io.modelcontextprotocol.server.name` label, set in
  `.goreleaser.yaml`, before it will list it; it refuses a version it
  has seen. `mcp-publisher` is pinned by tag and verified against the
  registry's own release signature: bump `MCP_PUBLISHER_VERSION`
  deliberately. The job is separate from `goreleaser` so a registry
  failure fails the listing, not the release: re-run the job alone. A
  test in `internal/cli` holds `server.json` to the image's name and
  label and to a command evic takes.
- `Casks/evic.rb` in `hungovercoders/homebrew-tap`, for `brew install
  hungovercoders/tap/evic`. It names each man page: a test in
  `scripts/clidocs` fails when a command is added without one.
- The `v0` tag, moved to the release so `setup-evic@v0` follows it.

`task snapshot` builds the archives locally without publishing, signing
or SBOMs.

## The installers

`install.sh` (Linux, macOS) and `install.ps1` (Windows) resolve the latest
release through the GitHub API, download the archive for the platform,
check it against `checksums.txt` and install the binary. `EVIC_VERSION`
pins a version, `EVIC_INSTALL_DIR` chooses the directory and
`EVIC_DOWNLOAD_BASE` points at a mirror. A tag with a suffix
(`v0.2.0-rc.1`) is marked a prerelease and never becomes "latest".

## The action

`setup-evic/` is a composite action that does what `install.sh` does on a
runner, for all three OSes. It keeps no cache: a cached binary would go
on `PATH` unchecked. It depends on the
archive names and `checksums.txt` too. `action-test.yml` runs it on each
OS on pull requests and pushes to `main` that touch `setup-evic/**`, the
installers or the workflow, and by hand. There it installs the latest
release, so its steps may use only what that release has. `release.yml`
also calls it as its `setup-evic` job once a release is out, with the
tag, and checks that the version installed is that one. (A `release`
trigger would never fire: the release is made with `GITHUB_TOKEN`, which
starts no workflows.) A failure there marks the release run red with the
release already published: fix the action and run `action-test.yml` by
hand.
