#!/bin/sh
# Tests the wrapper (IM-3, IM-4, IM-5, W1, outputs) with Anthropic's script replaced by one that prints its environment.
#   sh image/sandbox/wrapper_test.sh
set -eu
here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/run/work-item"
# The secret as the fetch container leaves it: URL-safe base64 JSON without padding.
write_secret() {
	printf '%s' "{\"sessions_token\":\"tok/+=\",\"environment_variables\":{$1\"GITHUB_TOKEN\":\"agentd-ph-1\",\"QUOTED\":\"a b'c\",\"ANTHROPIC_BASE_URL\":\"evil\",\"1BAD\":\"x\",\"BAD\\n\":\"y\"}}" |
		base64 | tr -d '\n=' | tr '/+' '_-' > "$tmp/run/work-item/secret"
}
write_secret ''
printf 'sesn_1' > "$tmp/run/work-item/session_id"
printf 'https://agentd.example:8443/' > "$tmp/run/work-item/base_url"
printf '#!/bin/sh\nenv\n' > "$tmp/fake-worker"
# The relay records each command's arguments; its wait fails when FAIL_WAIT is set.
cat > "$tmp/fake-relay" <<RELAY
#!/bin/sh
echo "\$*" >> "$tmp/relay.\$1"
[ "\$1" = wait ] && [ -n "\${FAIL_WAIT:-}" ] && exit 1
exit 0
RELAY
chmod +x "$tmp/fake-worker" "$tmp/fake-relay"
printf 'CA\n' > "$tmp/ca.crt"
# agentd's session and files API, for a cloud session's file staging (IM-5).
mkdir -p "$tmp/bin"
cat > "$tmp/bin/curl" <<'CURL'
#!/bin/sh
out=""; url=""; form=""; method=GET
while [ $# -gt 0 ]; do case "$1" in -o) out="$2"; shift 2 ;; -H) shift 2 ;; -F) form="$2"; shift 2 ;; -X) method="$2"; shift 2 ;; -*) shift ;; *) url="$1"; shift ;; esac; done
[ -n "${FAIL_CURL:-}" ] && exit 22
# Uploads answer with a fresh id; the log records each upload and each delete.
case "$method $url" in
"POST "*/v1/files | "GET "*/v1/files)
	[ -n "${FAIL_UPLOAD:-}" ] && exit 22
	n=$(($(wc -l < "$UPLOAD_LOG") + 1))
	echo "up file_$n $form" >> "$UPLOAD_LOG"
	printf '{"id":"file_%s"}' "$n" ;;
"DELETE "*/v1/files/*) echo "delete ${url##*/}" >> "$UPLOAD_LOG" ;;
*/v1/sessions/*) printf '%s' '{"resources":[{"type":"file","file_id":"file_a","mount_path":"/data.csv"},{"type":"file","file_id":"file_b"},{"type":"memory_store"}]}' > "$out" ;;
*/v1/files/*/content) printf 'content of %s' "$url" > "$out" ;;
esac
CURL
chmod +x "$tmp/bin/curl"

run() {
	env -i PATH="$tmp/bin:$PATH" CMA_SHARED_DIR="$tmp/run" AGENTD_ANTHROPIC_WORKER="$tmp/fake-worker" AGENTD_RELAY="$tmp/fake-relay" AGENTD_PROXY_CA="$tmp/ca.crt" AGENTD_SYSTEM_CA="$tmp/ca.crt" "$@" sh "$here/wrapper.sh"
}
# The cloud image, with a fresh uploads directory for each run's staged files.
cloud() {
	run AGENTD_CLOUD=1 AGENTD_UPLOADS_DIR="$(mktemp -d "$tmp/uploads.XXXXXX")" "$@"
}
fail() { echo "FAIL: $1" >&2; exit 1; }

out="$(run)"
echo "$out" | grep -qx 'GITHUB_TOKEN=agentd-ph-1' || fail "the secret's variable is not exported"
echo "$out" | grep -qx "QUOTED=a b'c" || fail "a value with spaces and quotes is not kept whole"
echo "$out" | grep -q '^ANTHROPIC_BASE_URL=' && fail "an ANTHROPIC_ variable from the secret was exported"
echo "$out" | grep -q '^1BAD=' && fail "a name that is not a shell name was exported"
echo "$out" | grep -q '^BAD' && fail "a name with a trailing newline was exported"
echo "$out" | grep -qi '_proxy=' && fail "proxy set though the secret names none"
[ -e "$tmp/relay.serve" ] && fail "the relay started though the secret names no proxy"
echo "$out" | grep -qx 'KUBERNETES_SERVICE_HOST=169.254.169.254' || fail "the isolation probe has no stand-in host"
out="$(cloud)"
echo "$out" | grep -qi '_proxy=' && fail "a cloud session got a proxy though its secret names none"
[ -e "$tmp/relay.serve" ] && fail "the relay started in a cloud session whose secret names no proxy"

# A self-hosted image leaves a session's own proxy setting as it is.
write_secret '"HTTPS_PROXY":"http://proxy-env-a.ws-b:8080",'
out="$(run)"
echo "$out" | grep -qx 'HTTPS_PROXY=http://proxy-env-a.ws-b:8080' || fail "a self-hosted session's HTTPS_PROXY was changed"
echo "$out" | grep -qi '^no_proxy=' && fail "a self-hosted session got NO_PROXY"
[ -e "$tmp/relay.serve" ] && fail "the relay started in a self-hosted image"

# W1, IM-4: in the cloud image the secret's HTTPS_PROXY is the pair proxy, reached through the relay.
out="$(cloud AGENTD_SESSION_TOKEN_URL=https://ctl.agentd:8443/v1/session-tokens)"
for v in HTTPS_PROXY HTTP_PROXY https_proxy http_proxy; do
	echo "$out" | grep -qx "$v=http://127.0.0.1:3128" || fail "$v is not the relay"
done
echo "$out" | grep -i '_proxy=' | grep -q -e '@' -e 'tok' -e 'sesn_1' && fail "a proxy variable carries userinfo"
echo "$out" | grep -qx 'NO_PROXY=agentd.example' || fail "NO_PROXY is not agentd's host"
echo "$out" | grep -qx 'no_proxy=agentd.example' || fail "no_proxy is not agentd's host"
echo "$out" | grep -qx "NODE_EXTRA_CA_CERTS=$tmp/ca.crt" || fail "the proxy CA is not trusted"
i=0; until [ -s "$tmp/relay.serve" ] || [ $i -ge 50 ]; do sleep 0.1; i=$((i + 1)); done
grep -qx -- "serve -listen 127.0.0.1:3128 -upstream http://proxy-env-a.ws-b:8080 -work-item $tmp/run/work-item -token-url https://ctl.agentd:8443/v1/session-tokens -ca $tmp/ca.crt" "$tmp/relay.serve" ||
	fail "the relay was not started on the secret's proxy and the work item: $(cat "$tmp/relay.serve")"
grep -qx -- 'wait -relay 127.0.0.1:3128 -target api.anthropic.com:443 -timeout 120s' "$tmp/relay.wait" ||
	fail "the wrapper did not wait 120 s for a CONNECT through the relay: $(cat "$tmp/relay.wait")"
cloud AGENTD_PROXY_WAIT_SECONDS=30 > /dev/null
tail -n 1 "$tmp/relay.wait" | grep -q -- '-timeout 30s$' || fail "AGENTD_PROXY_WAIT_SECONDS does not set the wait"
if cloud FAIL_WAIT=1 2>/dev/null | grep -q '^GITHUB_TOKEN='; then fail "the worker started though no CONNECT got through"; fi
write_secret ''
# IM-5: a cloud session's files land under the uploads directory, read-only, where live puts them.
staged() {
	env -i PATH="$tmp/bin:$PATH" CMA_SHARED_DIR="$tmp/run" AGENTD_ANTHROPIC_WORKER="$tmp/fake-worker" AGENTD_PROXY_CA="$tmp/ca.crt" AGENTD_SYSTEM_CA="$tmp/ca.crt" \
		AGENTD_CLOUD=1 AGENTD_UPLOADS_DIR="$tmp/uploads" "$@" sh "$here/wrapper.sh" >/dev/null
}
staged
[ -f "$tmp/uploads/data.csv" ] && [ -f "$tmp/uploads/file_b" ] || fail "files were not staged under the uploads directory"
[ ! -w "$tmp/uploads/data.csv" ] || fail "a staged file is writable"
grep -q 'file_a/content' "$tmp/uploads/data.csv" || fail "data.csv does not hold file_a"
chmod -R u+w "$tmp/uploads" && rm -rf "$tmp/uploads"
if staged FAIL_CURL=1 2>/dev/null; then fail "a failed read of the session ran the worker anyway"; fi

# Outputs (agentd D24, FO-2): a cloud session's files under the outputs directory are uploaded with
# the session token while the worker runs and once more at exit, each again only when it changes.
# Becomes the wrapper: run it in a subshell, ( outputs ... ) or outputs ... &, so a signal to $! reaches it.
outputs() {
	dir="$1"; shift
	exec env -i PATH="$tmp/bin:$PATH" CMA_SHARED_DIR="$tmp/run" AGENTD_ANTHROPIC_WORKER="$tmp/out-worker" AGENTD_PROXY_CA="$tmp/ca.crt" AGENTD_SYSTEM_CA="$tmp/ca.crt" \
		AGENTD_CLOUD=1 AGENTD_UPLOADS_DIR="$(mktemp -d "$tmp/uploads.XXXXXX")" AGENTD_OUTPUTS_DIR="$dir" UPLOAD_LOG="$tmp/uploads.log" \
		AGENTD_OUTPUT_SYNC_SECONDS=1 "$@" sh "$here/wrapper.sh" > /dev/null 2>&1
}
cat > "$tmp/out-worker" <<WORKER
#!/bin/sh
mkdir -p "\$OUT/sub"
echo one > "\$OUT/a.txt"
echo semi > "\$OUT/sub/b;v2.txt"
sleep 2.5
echo changed > "\$OUT/a.txt"
exit 3
WORKER
chmod +x "$tmp/out-worker"
o="$tmp/outputs"; mkdir -p "$o"; touch "$o/.keep"; : > "$tmp/uploads.log"
status=0; (outputs "$o" OUT="$o") || status=$?
[ "$status" -eq 3 ] || fail "the wrapper did not exit with the worker's status: $status"
log="$(cat "$tmp/uploads.log")"
[ "$(grep -c '^up .*a.txt' "$tmp/uploads.log")" -eq 2 ] || fail "a.txt is not sent once and again when changed: $log"
[ "$(grep -c '^up .*b;v2.txt' "$tmp/uploads.log")" -eq 1 ] || fail "an unchanged output was sent again, or not at all: $log"
grep -qF " file=@\"$o/sub/b;v2.txt\"" "$tmp/uploads.log" || fail "a path with ; is not quoted for curl: $log"
# The first a.txt is replaced: deleted only after its new version is saved, and nothing else is.
first="$(grep '^up .*a.txt' "$tmp/uploads.log" | head -n 1 | cut -d' ' -f2)"
if [ "$(grep -c '^delete' "$tmp/uploads.log")" -ne 1 ] || ! grep -qx "delete $first" "$tmp/uploads.log"; then
	fail "the replaced a.txt was not the one output deleted: $log"
fi
[ "$(grep -n "^delete $first" "$tmp/uploads.log" | cut -d: -f1)" -gt "$(grep -n '^up .*a.txt' "$tmp/uploads.log" | tail -n 1 | cut -d: -f1)" ] ||
	fail "the old a.txt was deleted before its new version was saved: $log"
grep -q '\.keep' "$tmp/uploads.log" && fail "the directory's .keep marker was uploaded"

# A failed upload is retried later and never fails the session.
o="$tmp/outputs-fail"; mkdir -p "$o"; : > "$tmp/uploads.log"
status=0; (outputs "$o" OUT="$o" FAIL_UPLOAD=1) || status=$?
[ "$status" -eq 3 ] || fail "a failed upload changed the session's exit status: $status"

# SIGTERM reaches the worker, and its last outputs are still saved.
cat > "$tmp/out-worker" <<WORKER
#!/bin/sh
trap 'echo last > "\$OUT/last.txt"; exit 0' TERM
while :; do sleep 0.1; done
WORKER
o="$tmp/outputs-term"; mkdir -p "$o"; : > "$tmp/uploads.log"
outputs "$o" OUT="$o" AGENTD_OUTPUT_SYNC_SECONDS=60 &
pid=$!
sleep 1
kill -TERM "$pid"
status=0; wait "$pid" || status=$?
[ "$status" -eq 0 ] || fail "the wrapper did not exit with the stopped worker's status: $status"
grep -q 'last.txt' "$tmp/uploads.log" || fail "the worker's last output was not saved at exit"
echo "wrapper: ok"
