# agentd's sandbox image: Anthropic's cma-sandbox, unchanged, with the proxy's CA certificate and
# agentd-sandbox installed at cma-sandbox-worker's path, because the chart fixes the worker's
# command. agentd-sandbox is a static Go binary: it runs the relay to the pair proxy, stages a cloud
# session's files, saves its outputs, and runs Anthropic's script, kept as
# cma-sandbox-worker-anthropic. Build from the repository root (Dockerfile.dockerignore keeps the context small):
#
#   docker buildx build -f image/sandbox/Dockerfile -t agentd-sandbox .
#   docker buildx build -f image/sandbox/Dockerfile --build-arg AGENTD_CLOUD=1 \
#     --build-arg AGENTD_SESSION_TOKEN_URL=https://<controller>:8443/v1/session-tokens \
#     --build-context proxy-ca=<dir with ca.crt> -t agentd-sandbox:cloud .
#
# Without AGENTD_SESSION_TOKEN_URL the relay sends no Bearer token. proxy-ca's ca.crt is the root
# that signs both the proxy's interception certificates and the controller's certificate.
#
# Digests read 2026-11-22 (golang:1.27.5 on 2026-12-12): cma-sandbox 0.1.0 and golang, both multi-arch. CI fails a FROM
# that is not pinned, and a layer that is not one of the COPY steps below.
ARG BASE=us-docker.pkg.dev/anthropic-public-registry/sandboxes/cma-sandbox:0.1.0@sha256:d686b816635367985352f25a28801d89a1953d0b1beff347b1a6e14e77b11956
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
ARG AGENTD_SESSION_TOKEN_URL=""
ENV AGENTD_CLOUD=${AGENTD_CLOUD} AGENTD_SESSION_TOKEN_URL=${AGENTD_SESSION_TOKEN_URL}
COPY --from=anthropic /usr/local/bin/cma-sandbox-worker /usr/local/bin/cma-sandbox-worker-anthropic
COPY --from=proxy-ca /ca.crt /usr/local/share/agentd/proxy-ca.crt
COPY --from=agentd /out/agentd-sandbox /usr/local/bin/cma-sandbox-worker
# live's cloud mounts a session's files under /mnt/session; Anthropic's image has no such directory.
COPY --chown=1001:1000 image/sandbox/session/ /mnt/session/
