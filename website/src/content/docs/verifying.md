---
title: "Verifying a release"
description: "Check an evic release before you trust it: the checksums, the cosign signature on checksums.txt and on the container image, the per-archive SBOMs and the licence notices."
---
Every evic release ships three things that let you check a download before
you trust it:

| File | What it is |
| --- | --- |
| `checksums.txt` | SHA-256 of every archive and every `.deb`, `.rpm` and `.apk` package in the release |
| `checksums.txt.sigstore.json` | a [cosign](https://docs.sigstore.dev/) signature over `checksums.txt`, as a Sigstore bundle: the signature, the certificate it was made with and the transparency log's proof, in one file |
| `<archive>.sbom.json` | an SPDX SBOM listing every Go module compiled into that archive |

`install.sh`, `install.ps1` and the `setup-evic` action already check the
archive against `checksums.txt` and refuse to install on a mismatch. That
catches a corrupted or truncated download. It does not prove who produced
the release: for that, verify the signature. With cosign installed, the
installers do that too before they install, and the action does on
Linux and macOS.

## Verify the signature

Signing is keyless: there is no evic private key. cosign gets a
short-lived certificate from Sigstore's CA, bound to the identity of the
GitHub Actions workflow that built the release, and records the signature
in a public transparency log. Verifying checks that chain.

You need [cosign](https://github.com/sigstore/cosign#installation), version
3 or later.

```sh
VERSION=v0.2.0
BASE="https://github.com/hungovercoders/evic/releases/download/$VERSION"

curl -fsSLO "$BASE/checksums.txt"
curl -fsSLO "$BASE/checksums.txt.sigstore.json"

cosign verify-blob checksums.txt \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/hungovercoders/evic/\.github/workflows/release\.yml@refs/tags/' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com'
```

Expect `Verified OK`.

The two `--certificate-*` flags are the point of the exercise, so do not
drop them: they say that this was signed by the release workflow in this
repository, running on a tag. Without them cosign confirms only that
somebody signed the file.

Then check your archive, or package, against the file you just verified:

```sh
sha256sum --ignore-missing -c checksums.txt   # macOS: shasum -a 256 -c
```

The signature vouches for `checksums.txt` and `checksums.txt` vouches for
the archive, which is why only one file needs signing.

## Verify the container image

The image `ghcr.io/hungovercoders/evic` is signed by the same workflow,
keyless, so the same two identity flags apply:

```sh
cosign verify ghcr.io/hungovercoders/evic:0.2.0 \
  --certificate-identity-regexp '^https://github\.com/hungovercoders/evic/\.github/workflows/release\.yml@refs/tags/' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com'
```

cosign prints the verified signatures as JSON, and exits non-zero if there
are none from that identity. To pin what you run to what you verified, use
the digest it reports: `ghcr.io/hungovercoders/evic@sha256:…`.

## Read the SBOM

Each archive has a matching `<archive>.sbom.json` listing the module
versions compiled into it, which is more reliable than reading the
repository's `go.mod`: it describes the file you downloaded.

```sh
curl -fsSLO "$BASE/evic_0.2.0_linux_amd64.tar.gz.sbom.json"

# What is in it, and at which version?
jq -r '.packages[] | "\(.name) \(.versionInfo)"' evic_0.2.0_linux_amd64.tar.gz.sbom.json | sort
```

The module set differs by platform (cobra pulls in `mousetrap` on Windows
only), which is why the SBOM is per archive and not per release. Tools that
read SPDX (Grype, Trivy, Dependency-Track) can scan it directly:

```sh
grype sbom:evic_0.2.0_linux_amd64.tar.gz.sbom.json
```

## Licences

Every archive also contains `THIRD_PARTY_NOTICES.md`, with the full
licence text of every module compiled into that binary, beside evic's own
`LICENSE`. [The licence page](licence.md) lists them.

## If verification fails

A checksum mismatch or a failed signature on a file you downloaded from
the releases page is worth reporting: see
[SECURITY.md](https://github.com/hungovercoders/evic/blob/main/SECURITY.md).
Please do not open a public issue for it.
