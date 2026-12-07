# Releasing

evic has not been released yet, and the pipeline below has not run. It is
apic's, cut down to what evic ships today: archives, checksums, a
signature and SBOMs. Read apic's `docs/releasing.md` before growing it
(packages, an image, a Homebrew cask): the reasons for each choice are
written down there.

## Cutting a release

1. In `CHANGELOG.md`, rename `## Unreleased` to `## 0.1.0 - 2027-01-15`
   (the version and the date) and add a fresh, empty `## Unreleased` above
   it. Merge that.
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

`task snapshot` builds the archives locally without publishing, signing
or SBOMs.

## The installers

`install.sh` (Linux, macOS) and `install.ps1` (Windows) resolve the latest
release through the GitHub API, download the archive for the platform,
check it against `checksums.txt` and install the binary. `EVIC_VERSION`
pins a version, `EVIC_INSTALL_DIR` chooses the directory and
`EVIC_DOWNLOAD_BASE` points at a mirror. A tag with a suffix
(`v0.2.0-rc.1`) is marked a prerelease and never becomes "latest".
