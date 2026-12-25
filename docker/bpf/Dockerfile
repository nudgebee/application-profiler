FROM golang:1.27.5-alpine AS agentbuild
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /go/src/github.com/nudgebee/application-profiler
COPY . /go/src/github.com/nudgebee/application-profiler
RUN go get -d -v ./...
WORKDIR /go/src/github.com/nudgebee/application-profiler/cmd/agent
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /go/bin/agent

FROM alpine:3.24.4 AS flamegraph
RUN apk add --no-cache git \
    && git clone --depth 1 https://github.com/brendangregg/FlameGraph

# One Red Hat UBI 9 image for every platform.
FROM registry.access.redhat.com/ubi9/ubi-minimal
ARG IMAGE_VERSION=dev
ARG IMAGE_RELEASE=1
LABEL name="nudgebee-application-profiler-bpf" \
      maintainer="nudgebee" \
      vendor="nudgebee" \
      version="${IMAGE_VERSION}" \
      release="${IMAGE_RELEASE}" \
      summary="Nudgebee application profiler (bpf)" \
      description="Profiles processes with eBPF, and Go processes through pprof."
# tar and gzip: the NudgeBee runner copies the result out of the pod with tar, and
# the agent compresses it with gzip.
# kmod and xz: bcc loads and unpacks the kernel headers when the node has none.
COPY docker/almalinux.repo /etc/yum.repos.d/almalinux.repo
RUN microdnf update -y \
    && microdnf install -y --nodocs --setopt=install_weak_deps=0 \
        gzip iproute kmod procps-ng python3-bcc strace tar util-linux xz \
        perl-interpreter perl-Getopt-Long perl-open \
    && microdnf clean all \
    && rm /etc/yum.repos.d/almalinux.repo
COPY LICENSE NOTICE /licenses/
COPY --from=agentbuild /go/bin/agent /app/agent
COPY --chmod=0755 contrib/get-ps-command.sh /app/get-ps-command.sh
COPY --from=flamegraph /FlameGraph /app/FlameGraph
COPY --chmod=0755 contrib/bpf/profile.py /app/bcc-profiler/profile
# profile.py's interpreter path.
RUN ln -s python3 /usr/bin/python && python -c 'import bcc'

# Runs as root: the debugger pod is privileged and reads other containers' processes.
CMD [ "/app/agent" ]
