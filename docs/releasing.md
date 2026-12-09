# Releasing

evic has not been released yet, and the pipeline below has not run:
goreleaser's config is unchecked and nothing here has been published. It
is apic's pipeline; apic's `docs/releasing.md` has the reason for each
choice. Expect the first tag to need a fix or two, and cut a prerelease
(`v0.1.0-rc.1`) first: it publishes without touching the tap, `latest`
or the `v0` tag.

Before the first release, once: add the `HOMEBREW_TAP_GITHUB_TOKEN`
repository secret (a fine-grained token with contents write on
`hungovercoders/homebrew-tap` only; `release.yml` stops without it), and
after it, make the `ghcr.io/hungovercoders/evic` package public.

## Cutting a release

1. In `CHANGELOG.md`, rename `## Unreleased` to `## 0.1.0 - 2027-01-15`
   (the version and the date) and add a fresh, empty `## Unreleased` above
   it. Run `task docs:changelog`, so the site's page follows. Merge that.
2. Tag the merge commit and push the tag:

   ```sh
   git tag v0.1.0 && git push origin v0.1.0
   ```

3. `release.yml` runs on the tag: it takes the version's section of
   `CHANGELOG.md` as the release notes (`task notes -- 0.1.0` prints it,
   and fails when it is empty), then runs goreleaser.

## What a release contains

- `evic_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows) for Linux, macOS
  and Windows on amd64 and arm64, each holding the binary, `README.md`,
  `LICENSE`, `THIRD_PARTY_NOTICES.md` and shell completions. **The archive
  names are a contract**: `install.sh` and `install.ps1` build them from
  the version, the OS and the architecture.
- `checksums.txt`, naming every archive with its SHA-256, and its keyless
  cosign signature and certificate. One signature covers the release:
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
runner, for all three OSes, and caches the binary. It depends on the
archive names and `checksums.txt` too. `action-test.yml` runs it on each
OS when a release is published and by hand. After the first release, give
it apic's triggers as well (pull requests and pushes to `main` touching
`setup-evic/**`, the installers or the workflow); before one they would
fail, having nothing to install.
