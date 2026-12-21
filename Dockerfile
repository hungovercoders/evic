# The evic image: the static binary on scratch, with the CA bundle it
# needs to reach AWS over TLS. goreleaser builds it (dockers_v2 in
# .goreleaser.yaml) for linux/amd64 and linux/arm64, putting each
# platform's binary at $TARGETPLATFORM/evic in the build context, with
# LICENSE and THIRD_PARTY_NOTICES.md beside it.
#
#   docker run --rm -p 127.0.0.1:4010:4010 ghcr.io/hungovercoders/evic
#   docker run --rm -p 127.0.0.1:4010:4010 -e AWS_REGION -e AWS_ACCESS_KEY_ID \
#     -e AWS_SECRET_ACCESS_KEY ghcr.io/hungovercoders/evic serve --addr 0.0.0.0:4010 --bus payments
#
# The image is a distribution of evic and of everything compiled into it,
# so it carries the same licence and notices as the archives, in
# /usr/share/doc/evic. The CA bundle is Mozilla's certificate store
# (MPL-2.0) as Alpine packages it; CA-CERTIFICATES.md names the package
# and version it came from and where its source is.
#
# The Alpine stage only lays out files, so it runs on the build platform:
# no emulation is needed for the arm64 image.
# By digest, so the CA bundle is the one that was looked at; Dependabot
# moves it.
FROM --platform=$BUILDPLATFORM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS rootfs
RUN mkdir -p /rootfs/etc/ssl/certs /rootfs/tmp /rootfs/usr/share/doc/evic \
 && cp /etc/ssl/certs/ca-certificates.crt /rootfs/etc/ssl/certs/ \
 && chmod 1777 /rootfs/tmp \
 && pkg=$(apk list --installed ca-certificates-bundle) \
 && test -n "$pkg" \
 && printf '%s\n' \
      '# CA certificates' \
      '' \
      '/etc/ssl/certs/ca-certificates.crt is copied from this Alpine Linux package:' \
      '' \
      "    $pkg" \
      '' \
      "The certificates are Mozilla's CA certificate store, under the Mozilla" \
      'Public License 2.0: https://mozilla.org/MPL/2.0/' \
      '' \
      'Source: https://gitlab.alpinelinux.org/alpine/aports/-/tree/master/main/ca-certificates' \
      'and https://hg.mozilla.org/projects/nss/raw-file/tip/lib/ckfw/builtins/certdata.txt' \
      > /rootfs/usr/share/doc/evic/CA-CERTIFICATES.md

FROM scratch
ARG TARGETPLATFORM
COPY --from=rootfs /rootfs/ /
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/doc/evic/
COPY $TARGETPLATFORM/evic /evic
# evic listens on a socket and writes nothing, so it runs as nobody.
USER 65534:65534
EXPOSE 4010
ENTRYPOINT ["/evic"]
# Inside a container the loopback address reaches nobody: listen on every
# interface, and let `docker run -p 127.0.0.1:4010:4010` decide who gets in.
CMD ["serve", "--addr", "0.0.0.0:4010"]
