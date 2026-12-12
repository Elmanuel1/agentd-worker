#!/bin/sh
# agentd's wrapper, at cma-sandbox-worker's path. It waits for the work item the fetch container
# leaves in /run/cma, exports the work secret's environment_variables (ant does not), points
# a cloud session's tools at the relay to its pair proxy, stages a cloud session's files,
# then runs Anthropic's script, which runs ant: a cloud session's outputs are saved while it
# runs and once more when it exits. POSIX sh so it runs under busybox.
set -eu

SHARED_DIR="${CMA_SHARED_DIR:-/run/cma}"
WORK_ITEM_DIR="$SHARED_DIR/work-item"
ANTHROPIC_WORKER="${AGENTD_ANTHROPIC_WORKER:-/usr/local/bin/cma-sandbox-worker-anthropic}"
PROXY_CA="${AGENTD_PROXY_CA:-/usr/local/share/agentd/proxy-ca.crt}"
SYSTEM_CA="${AGENTD_SYSTEM_CA:-/etc/ssl/certs/ca-certificates.crt}"
RELAY="${AGENTD_RELAY:-/usr/local/bin/agentd-relay}"
RELAY_ADDR=127.0.0.1:3128

until [ -r "$WORK_ITEM_DIR/secret" ]; do sleep 1; done

# The secret is URL-safe base64 JSON, with or without padding.
payload() {
	s="$(tr '_-' '/+' < "$WORK_ITEM_DIR/secret")"
	case $((${#s} % 4)) in 2) s="$s==" ;; 3) s="$s=" ;; esac
	printf '%s' "$s" | base64 -d
}

# Each entry becomes an export; a name that is not a shell name, or that would replace the
# worker's own ANTHROPIC_* settings, is skipped.
exports="$(payload | jq -r '(.environment_variables // {}) | to_entries[]
	| select(.key | test("\\A[A-Za-z_][A-Za-z0-9_]*\\z"))
	| select(.key | startswith("ANTHROPIC_") | not)
	| "export \(.key)=\(.value | @sh)"')"
eval "$exports"

base_url="$(cat "$WORK_ITEM_DIR/base_url")"
agentd_host="$(printf '%s' "$base_url" | sed -E 's#^[a-z]+://##; s#[/:].*$##')"

# A cloud session's secret names its pair proxy in HTTPS_PROXY (agentd D63). Tools reach it through
# the relay, which adds the session token tools cannot send (W6). The worker starts only once a
# CONNECT through the relay gets the proxy's answer, so a waking proxy delays the first turn
# rather than failing it; past the wait the sandbox fails closed (EPC-24). A self-hosted image
# leaves the session's own proxy settings alone.
trust_proxy_ca() {
	[ -s "$PROXY_CA" ] || return 0
	bundle="$(mktemp)"
	cat "$SYSTEM_CA" "$PROXY_CA" > "$bundle"
	export SSL_CERT_FILE="$bundle" CURL_CA_BUNDLE="$bundle" REQUESTS_CA_BUNDLE="$bundle" NODE_EXTRA_CA_CERTS="$PROXY_CA"
}
if [ -n "${AGENTD_CLOUD:-}" ] && [ -n "${HTTPS_PROXY:-}" ]; then
	"$RELAY" serve -listen "$RELAY_ADDR" -upstream "$HTTPS_PROXY" -work-item "$WORK_ITEM_DIR" \
		-token-url "${AGENTD_SESSION_TOKEN_URL:-}" -ca "$PROXY_CA" &
	relay="http://$RELAY_ADDR"
	export HTTPS_PROXY="$relay" HTTP_PROXY="$relay" https_proxy="$relay" http_proxy="$relay"
	export NO_PROXY="$agentd_host" no_proxy="$agentd_host"
	trust_proxy_ca
	"$RELAY" wait -relay "$RELAY_ADDR" -target "${AGENTD_PROXY_PROBE:-api.anthropic.com:443}" \
		-timeout "${AGENTD_PROXY_WAIT_SECONDS:-120}s"
fi

# As live's cloud mounts them: a file's mount_path is under /mnt/session/uploads ("/data.csv" lands
# at /mnt/session/uploads/data.csv, no path at /mnt/session/uploads/<file id>), read-only. A failed
# read fails the sandbox rather than run the session without its files.
UPLOADS="${AGENTD_UPLOADS_DIR:-/mnt/session/uploads}"
stage_files() {
	session="$(cat "$WORK_ITEM_DIR/session_id")"
	token="$(payload | jq -r '.sessions_token')"
	auth="Authorization: Bearer $token"
	listing="$(mktemp)"
	curl -sf -H "$auth" -H 'anthropic-beta: managed-agents-2026-04-01' -o "$listing" "$base_url/v1/sessions/$session"
	jq -r '.resources[]? | select(.type == "file") | "\(.file_id)\t\(.mount_path // "")"' "$listing" > "$listing.files"
	while IFS="$(printf '\t')" read -r file_id mount_path; do
		rel="${mount_path#/mnt/session/uploads}"
		rel="${rel#/}"
		case "/$rel/" in */../*) echo "not staging $file_id: $mount_path leaves the uploads directory" >&2; exit 1 ;; esac
		target="$UPLOADS/${rel:-$file_id}"
		mkdir -p "$(dirname "$target")"
		curl -sf -H "$auth" -H 'anthropic-beta: files-api-2025-04-14' -o "$target" "$base_url/v1/files/$file_id/content"
		chmod 0444 "$target"
	done < "$listing.files"
	rm -f "$listing" "$listing.files"
}
if [ -n "${AGENTD_CLOUD:-}" ]; then
	stage_files
fi

# Off Kubernetes there is no API server for Anthropic's isolation check to probe, so it probes the
# metadata address again in its place.
export KUBERNETES_SERVICE_HOST="${KUBERNETES_SERVICE_HOST:-169.254.169.254}"
export KUBERNETES_SERVICE_PORT="${KUBERNETES_SERVICE_PORT:-80}"

# As live's cloud keeps them: what the session writes under /mnt/session/outputs is saved as its
# outputs, downloadable and listed by files.list(scope_id=<session>) (agentd D24, FO-2). The work
# token's upload is scoped to its session whatever the request says, and keeps a file's base name.
# A file is sent every AGENTD_OUTPUT_SYNC_SECONDS while the worker runs, so a turn's outputs arrive
# while the session lives, and once more after it exits. Each path keeps one output, its latest:
# a changed file is uploaded, then the output it replaces is deleted, so one always exists. A failed
# upload or delete is logged and retried at the next sync; it does not stop the session.
OUTPUTS="${AGENTD_OUTPUTS_DIR:-/mnt/session/outputs}"
SENT="$(mktemp -d)"
sync_outputs() {
	[ -d "$OUTPUTS" ] || return 0
	auth="Authorization: Bearer $(payload | jq -r '.sessions_token')"
	# The image's own marker that keeps the directory in git is not an output.
	find "$OUTPUTS" -type f ! -path "$OUTPUTS/.keep" | while IFS= read -r f; do
		# Per path: "<content sha256> <file id>" of the output last saved for it.
		state="$SENT/$(printf '%s' "$f" | sha256sum | cut -d' ' -f1)"
		sum="$(sha256sum "$f" | cut -d' ' -f1)"
		read -r last_sum last_id 2> /dev/null < "$state" || last_sum="" last_id=""
		if [ "$sum" != "$last_sum" ]; then
			# curl -F reads ; and , in a bare path as its own syntax; a quoted path is taken whole.
			quoted="$(printf '%s' "$f" | sed 's/[\\"]/\\&/g')"
			if id="$(curl -sf -H "$auth" -H 'anthropic-beta: files-api-2025-04-14' -F "file=@\"$quoted\"" "$base_url/v1/files" | jq -er '.id')"; then
				echo "$sum $id" > "$state"
				[ -n "$last_id" ] && echo "$last_id" >> "$SENT/stale"
			else
				echo "output $f not saved yet" >&2
			fi
		fi
	done
	[ -s "$SENT/stale" ] || return 0
	: > "$SENT/stale.left"
	while read -r old; do
		curl -sf -X DELETE -H "$auth" -H 'anthropic-beta: files-api-2025-04-14' -o /dev/null "$base_url/v1/files/$old" ||
			echo "$old" >> "$SENT/stale.left"
	done < "$SENT/stale"
	mv "$SENT/stale.left" "$SENT/stale"
}
if [ -n "${AGENTD_CLOUD:-}" ]; then
	"$ANTHROPIC_WORKER" "$@" &
	worker=$!
	signalled=""
	trap 'signalled=1; kill -TERM "$worker" 2>/dev/null || :' TERM INT
	(while sleep "${AGENTD_OUTPUT_SYNC_SECONDS:-15}"; do sync_outputs || :; done) &
	syncer=$!
	status=0
	wait "$worker" || status=$?
	# A trapped signal ends wait early with 128+signal: wait again for the worker's own status, which
	# the shell keeps even once it has exited.
	while [ -n "$signalled" ]; do
		signalled=""
		status=0
		wait "$worker" || status=$?
	done
	kill "$syncer" 2> /dev/null || :
	wait "$syncer" 2> /dev/null || :
	sync_outputs || :
	exit "$status"
fi
exec "$ANTHROPIC_WORKER" "$@"
