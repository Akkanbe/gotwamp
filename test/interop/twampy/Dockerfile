# nokia/twampy for the gotwamp interoperability tests (PLAN §8.1, I-14): the
# commit that fetch.sh pins, run from its source. make interop-twampy builds
# the image, and the tests run one container per process of the peer on the
# host network. The base is that of the twamp-light image.
FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 AS fetch
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates git
COPY fetch.sh /fetch.sh
RUN /fetch.sh /opt/twampy

FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09
RUN apt-get update \
    && apt-get install -y --no-install-recommends python3 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=fetch /opt/twampy /opt/twampy
ENV PYTHONPATH=/opt/twampy/src PYTHONDONTWRITEBYTECODE=1
USER nobody
