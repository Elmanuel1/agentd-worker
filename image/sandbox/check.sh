#!/bin/sh
# Fails unless the sandbox image is Anthropic's cma-sandbox pinned by digest plus only the COPY
# steps of the Dockerfile (IM-1, IM-2), with the relay built in a pinned Go stage (W6).
#   image/sandbox/check.sh agentd-sandbox:ci
set -eu
image="$1"
dockerfile="$(dirname "$0")/Dockerfile"
fail() { echo "FAIL: $1" >&2; exit 1; }

base="$(sed -n 's/^ARG BASE=//p' "$dockerfile")"
echo "$base" | grep -Eq '^us-docker\.pkg\.dev/anthropic-public-registry/sandboxes/cma-sandbox:[^@]+@sha256:[0-9a-f]{64}$' ||
	fail "the base is not Anthropic's cma-sandbox pinned by digest: $base"
go_image="$(sed -n 's/^ARG GO_IMAGE=//p' "$dockerfile")"
echo "$go_image" | grep -Eq '^golang:[^@]+@sha256:[0-9a-f]{64}$' || fail "the relay's Go image is not pinned by digest: $go_image"
# shellcheck disable=SC2016 # the Dockerfile's own ${BASE}, matched as written
grep '^FROM' "$dockerfile" | grep -v -e '^FROM \${BASE}' -e '^FROM --platform=\$BUILDPLATFORM \${GO_IMAGE} AS relay$' -e '^FROM scratch AS no-proxy-ca$' -e '^FROM no-proxy-ca AS proxy-ca$' &&
	fail "a FROM other than the pinned base"

docker pull -q "$base" >/dev/null
layers() { docker image inspect -f '{{range .RootFS.Layers}}{{println .}}{{end}}' "$1" | sed '/^$/d'; }
steps() { docker history --no-trunc --format '{{.CreatedBy}}' "$1"; }
from=$(layers "$base" | wc -l)
[ "$(layers "$image" | head -n "$from")" = "$(layers "$base")" ] || fail "the image's first layers are not the pinned base's"
added=$(($(layers "$image" | wc -l) - from))
[ "$added" -eq 5 ] || fail "the image adds $added layers, want 5"
new=$(($(steps "$image" | wc -l) - $(steps "$base" | wc -l)))
steps "$image" | head -n "$new" | grep -Ev '^(COPY|ENV|ARG) ' && fail "a step that is not COPY, ENV or ARG"
[ "$(steps "$image" | head -n "$new" | grep -c '^COPY ')" -eq 5 ] || fail "want 5 COPY steps"
docker run --rm --entrypoint sh "$image" -c '[ -s /usr/local/bin/cma-sandbox-worker-anthropic ] && [ -x /usr/local/bin/agentd-relay ] && grep -q "^# agentd.s wrapper" /usr/local/bin/cma-sandbox-worker' ||
	fail "the wrapper is not at cma-sandbox-worker's path, or Anthropic's script or the relay is missing"
echo "sandbox image: ok"
