# agentd's sandbox image: Anthropic's cma-sandbox, unchanged, with the proxy's CA certificate, Python 3
# and agentd-sandbox installed at cma-sandbox-worker's path, because the chart fixes the worker's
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
# Digests read 2026-12-13 (cma-sandbox 0.1.2, whose ant 2.16.0 also downloads a coordinator's sub-agents'
# skills) and 2026-12-12 (golang:1.27.5), both multi-arch. CI fails a FROM
# that is not pinned, and a final-image layer that is not one of the COPY steps below.
ARG BASE=us-docker.pkg.dev/anthropic-public-registry/sandboxes/cma-sandbox:0.1.2@sha256:963388a0b9ea5664c59e6d5c515ae2a968330905331d2d047933f0cc9f2b1b5e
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

# Live's cloud sandboxes ship Python 3; Anthropic's image has none, and skills' scripts need it. The
# packages python3 adds to the pinned base are installed here and only their files copied below.
FROM ${BASE} AS python
USER root
RUN apk info -q | sort > /tmp/before && apk add --no-cache 'python3=~3.12' && apk info -q | sort > /tmp/after && \
    comm -13 /tmp/before /tmp/after | xargs apk info -qL | sed '/^$/d' > /tmp/files && \
    mkdir /out && tar -C / -cf - -T /tmp/files | tar -C /out -xf -

FROM scratch AS no-proxy-ca
COPY image/sandbox/empty.crt /ca.crt

FROM no-proxy-ca AS proxy-ca

FROM ${BASE}
ARG AGENTD_CLOUD=""
ENV AGENTD_CLOUD=${AGENTD_CLOUD}
COPY --from=anthropic /usr/local/bin/cma-sandbox-worker /usr/local/bin/cma-sandbox-worker-anthropic
COPY --from=proxy-ca /ca.crt /usr/local/share/agentd/proxy-ca.crt
COPY --from=agentd /out/agentd-sandbox /usr/local/bin/cma-sandbox-worker
COPY --from=python /out/ /
# live's cloud mounts a session's files under /mnt/session; Anthropic's image has no such directory.
COPY --chown=1001:1000 image/sandbox/session/ /mnt/session/
