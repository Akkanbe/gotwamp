# cerfcast/teaparty for the gotwamp interoperability tests (PLAN §8.3, I-12 and
# I-13): built by build.sh from the commit it pins. make interop-stamp builds
# the image, and the tests run one container per process of the peer on the
# host network. The Rust release is the one the suite was first run with
# without Docker. teaparty is GPL-3.0: do not publish the image.
FROM rust:1.100.1-slim-trixie@sha256:ad7ede69a91f2774ba938f9beeb7971568f056854f269b7be7b27cfb4d72062e AS build
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates git
COPY build.sh /build.sh
RUN /build.sh /out

FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979
COPY --from=build /out/ /usr/local/bin/
USER nobody
