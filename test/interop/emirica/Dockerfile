# emirica/twamp-protocol for the gotwamp interoperability tests (PLAN §8.3,
# I-15): both binaries, built by build.sh from the commit it pins. make
# interop-emirica builds the image, and the tests run one container per process
# of the peer on the host network. The peer refuses to run as root. The base is
# the Ubuntu release the suite was first run on without Docker.
FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 AS build
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates gcc git libc6-dev make
COPY build.sh /build.sh
RUN /build.sh /out

FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09
COPY --from=build /out/ /usr/local/bin/
USER nobody
