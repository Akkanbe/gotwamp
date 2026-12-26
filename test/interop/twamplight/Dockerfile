# getCUJO/twamp-light for the gotwamp interoperability tests (PLAN §8.3, I-16):
# both binaries, built by build.sh from the commit it pins. make
# interop-twamplight builds the image, and the tests run one container per
# process of the peer on the host network. The base is the Ubuntu release the
# suite was first run on without Docker.
FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 AS build
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates cmake g++ git make
COPY build.sh /build.sh
RUN /build.sh /out

FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09
RUN apt-get update \
    && apt-get install -y --no-install-recommends libstdc++6 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/ /usr/local/bin/
USER nobody
