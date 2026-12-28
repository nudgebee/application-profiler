FROM golang:1.27.5-alpine AS agentbuild
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /go/src/github.com/nudgebee/application-profiler
COPY . /go/src/github.com/nudgebee/application-profiler
RUN go get -d -v ./...
WORKDIR /go/src/github.com/nudgebee/application-profiler/cmd/agent
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /go/bin/agent

# bookworm, not bullseye: Debian 11 is past EOL and its security suite has
# moved to archive, so `apt-get install git` here 404s — this stage no longer
# builds at all on bullseye.
FROM python:3.15-slim-bookworm AS pyspybuild
# Not below 0.4.4: older releases hard-code CPython 3.14.0's struct offsets, and
# 3.14.5 moved the module table. There they read a garbage pointer as a dict, and
# looking up a thread name (-t) can walk zeroed memory without end while the
# target is stopped. 0.4.4 reads the offsets the interpreter publishes.
RUN pip3 install py-spy==0.4.4  \
    && apt-get update && apt-get install -y git \
    && git clone https://github.com/brendangregg/FlameGraph

# austin's own wheel needs glibc 2.38 although it is tagged manylinux2010, and UBI 9
# has 2.34, so build the same release here.
FROM registry.access.redhat.com/ubi9/ubi AS austinbuild
RUN dnf install -y gcc git-core
RUN git clone --depth 1 --branch v4.0.0 https://github.com/P403n1x87/austin /austin \
    && gcc -O3 -Wall -pthread /austin/src/*.c -o /usr/local/bin/austin \
    && austin --version

# One Red Hat UBI 9 image for every platform.
FROM registry.access.redhat.com/ubi9/ubi-minimal
ARG IMAGE_VERSION=dev
ARG IMAGE_RELEASE=1
LABEL name="nudgebee-application-profiler-python" \
      maintainer="nudgebee" \
      vendor="nudgebee" \
      version="${IMAGE_VERSION}" \
      release="${IMAGE_RELEASE}" \
      summary="Nudgebee application profiler (python)" \
      description="Profiles Python processes with py-spy and austin."
# tar and gzip: the NudgeBee runner copies the result out of the pod with tar, and
# the agent compresses it with gzip.
# util-linux: unshare and mount, to run austin on the target's own interpreter files.
RUN microdnf update -y \
    && microdnf install -y --nodocs --setopt=install_weak_deps=0 \
        gzip procps-ng python3.14 python3.14-pip strace tar util-linux \
        perl-interpreter perl-Getopt-Long perl-open \
    && microdnf clean all
COPY LICENSE NOTICE /licenses/
COPY --from=agentbuild /go/bin/agent /app/agent
COPY --chmod=0755 contrib/get-ps-command.sh /app/get-ps-command.sh
COPY --from=pyspybuild /FlameGraph /app/FlameGraph
COPY --from=pyspybuild /usr/local/bin/py-spy /app/py-spy
COPY --from=austinbuild /usr/local/bin/austin /usr/local/bin/austin
COPY --from=austinbuild /austin/LICENSE.md /licenses/LICENSE.austin
# austin 4 is the first release that can read CPython 3.14; on 3.7.0 a 3.14
# target is reported as "not a Python process". It only writes the binary MOJO
# format, so austin-python comes along for mojo2austin, which converts it back
# to the text format the raw artefact and flamegraph.pl are built around.
# austin-python 2.x drops its protobuf 3 dependency (1.7.1 pinned protobuf~=3.12,
# which carries GHSA-8qvm-5x2c-j2w7 and GHSA-7gcm-g887-7qv7); mojo2austin output is
# the same samples.
# pip is dropped afterwards: nothing runs it at profile time, and its vendored
# copies of setuptools and urllib3 carry CVEs that ship with the image otherwise.
RUN python3.14 -m pip install --no-cache-dir austin-python==2.6.0 \
    && microdnf remove -y python3.14-pip && microdnf clean all

# Runs as root: the debugger pod is privileged and reads other containers' processes.
CMD [ "/app/agent" ]
