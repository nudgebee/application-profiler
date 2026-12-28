FROM golang:1.27.5-alpine AS agentbuild
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /go/src/github.com/nudgebee/application-profiler
COPY . /go/src/github.com/nudgebee/application-profiler
RUN go get -d -v ./...
WORKDIR /go/src/github.com/nudgebee/application-profiler/cmd/agent
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /go/bin/agent

FROM alpine:3.25.1 AS flamegraph
RUN apk add --no-cache git \
    && git clone --depth 1 https://github.com/brendangregg/FlameGraph

# One Red Hat UBI 9 image for every platform.
FROM registry.access.redhat.com/ubi9/ubi-minimal
ARG IMAGE_VERSION=dev
ARG IMAGE_RELEASE=1
LABEL name="nudgebee-application-profiler-perf" \
      maintainer="nudgebee" \
      vendor="nudgebee" \
      version="${IMAGE_VERSION}" \
      release="${IMAGE_RELEASE}" \
      summary="Nudgebee application profiler (perf)" \
      description="Profiles processes with perf."
# tar and gzip: the NudgeBee runner copies the result out of the pod with tar, and
# the agent compresses it with gzip.
COPY docker/almalinux.repo /etc/yum.repos.d/almalinux.repo
RUN microdnf update -y \
    && microdnf install -y --nodocs --setopt=install_weak_deps=0 \
        gzip perf procps-ng tar \
        perl-interpreter perl-Getopt-Long perl-open \
    && microdnf clean all \
    && rm /etc/yum.repos.d/almalinux.repo
COPY LICENSE NOTICE /licenses/
COPY --from=agentbuild /go/bin/agent /app/agent
COPY --chmod=0755 contrib/get-ps-command.sh /app/get-ps-command.sh
COPY --from=flamegraph /FlameGraph /app/FlameGraph
RUN mv /usr/bin/perf /app/perf && /app/perf version

# Runs as root: the debugger pod is privileged and reads other containers' processes.
CMD [ "/app/agent" ]
