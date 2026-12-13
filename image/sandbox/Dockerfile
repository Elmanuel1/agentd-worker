# agentd's sandbox image: Anthropic's cma-sandbox, unchanged, with the proxy's CA certificate and
# agentd-sandbox installed at cma-sandbox-worker's path, because the chart fixes the worker's
# command. agentd-sandbox is a static Go binary: it runs the relay to the pair proxy, stages a cloud
# session's files, saves its outputs, and runs Anthropic's script, kept as
# cma-sandbox-worker-anthropic. Build from the repository root (Dockerfile.dockerignore keeps the context small):
#
#   docker buildx build -f image/sandbox/Dockerfile -t agentd-sandbox .
#   docker buildx build -f image/sandbox/Dockerfile --build-arg AGENTD_CLOUD=1 \
#     --build-context proxy-ca=<dir with ca.crt> -t agentd-sandbox:cloud .
#
# proxy-ca's ca.crt is the root that signs both the proxy's interception certificates and the
# controller's certificate. The controller's session-token URL is not built in: it comes with the
# pair proxy, as AGENTD_SESSION_TOKEN_URL in the work secret's environment variables, and without
# it the relay sends no Bearer token.
#
# Digests read 2026-12-13 (cma-sandbox 0.1.1) and 2026-12-12 (golang:1.27.5), both multi-arch. CI fails a FROM
# that is not pinned, and a layer that is not one of the COPY steps below.
ARG BASE=us-docker.pkg.dev/anthropic-public-registry/sandboxes/cma-sandbox:0.1.1@sha256:57e4b07e9199b1ccd78893f3bba1f13d046575329e6ece5396efd06230bdb234
ARG GO_IMAGE=golang:1.27.5@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb

FROM ${BASE} AS anthropic

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS agentd
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/agentd-sandbox cmd/agentd-sandbox
COPY internal/ids internal/ids
COPY internal/relay internal/relay
COPY internal/sandbox internal/sandbox
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags=-s -o /out/agentd-sandbox ./cmd/agentd-sandbox

FROM scratch AS no-proxy-ca
COPY image/sandbox/empty.crt /ca.crt

FROM no-proxy-ca AS proxy-ca

FROM ${BASE}
ARG AGENTD_CLOUD=""
ENV AGENTD_CLOUD=${AGENTD_CLOUD}
COPY --from=anthropic /usr/local/bin/cma-sandbox-worker /usr/local/bin/cma-sandbox-worker-anthropic
COPY --from=proxy-ca /ca.crt /usr/local/share/agentd/proxy-ca.crt
COPY --from=agentd /out/agentd-sandbox /usr/local/bin/cma-sandbox-worker
# live's cloud mounts a session's files under /mnt/session; Anthropic's image has no such directory.
# Its chart runs the worker with a read-only root filesystem, so uploads and outputs are links into
# /tmp, which the chart mounts writable; agentd-sandbox creates their targets.
COPY image/sandbox/session/ /mnt/session/
