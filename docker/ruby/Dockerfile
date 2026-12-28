FROM golang:1.27.5-alpine AS agentbuild
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /go/src/github.com/nudgebee/application-profiler
COPY . /go/src/github.com/nudgebee/application-profiler
RUN go get -d -v ./...
WORKDIR /go/src/github.com/nudgebee/application-profiler/cmd/agent
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /go/bin/agent

# Built on UBI too, because rbspy links the build image's glibc.
FROM registry.access.redhat.com/ubi9/ubi AS rbspybuild
RUN dnf install -y cargo gcc git-core
WORKDIR /
RUN git clone --depth 1 https://github.com/brendangregg/FlameGraph \
    && git clone --depth 1 --branch v0.27.0 https://github.com/rbspy/rbspy
WORKDIR /rbspy
# rbspy's cargo config names a cross compiler, aarch64-linux-gnu-gcc, as the arm64
# linker. UBI has no such command, and this stage builds natively, so use gcc.
ENV CARGO_TARGET_AARCH64_UNKNOWN_LINUX_GNU_LINKER=gcc
RUN cargo build --release

# One Red Hat UBI 9 image for every platform.
FROM registry.access.redhat.com/ubi9/ubi-minimal
ARG IMAGE_VERSION=dev
ARG IMAGE_RELEASE=1
LABEL name="nudgebee-application-profiler-ruby" \
      maintainer="nudgebee" \
      vendor="nudgebee" \
      version="${IMAGE_VERSION}" \
      release="${IMAGE_RELEASE}" \
      summary="Nudgebee application profiler (ruby)" \
      description="Profiles Ruby processes with rbspy."
# tar and gzip: the NudgeBee runner copies the result out of the pod with tar, and
# the agent compresses it with gzip.
RUN microdnf update -y \
    && microdnf install -y --nodocs --setopt=install_weak_deps=0 \
        gzip procps-ng strace tar \
        perl-interpreter perl-Getopt-Long perl-open \
    && microdnf clean all
COPY LICENSE NOTICE /licenses/
COPY --from=agentbuild /go/bin/agent /app/agent
COPY --chmod=0755 contrib/get-ps-command.sh /app/get-ps-command.sh
COPY --from=rbspybuild /FlameGraph /app/FlameGraph
COPY --from=rbspybuild /rbspy/target/release/rbspy /app/rbspy
RUN /app/rbspy --version

# Runs as root: the debugger pod is privileged and reads other containers' processes.
CMD [ "/app/agent" ]
