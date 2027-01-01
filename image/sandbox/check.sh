#!/bin/sh
# shellcheck disable=SC2016 # the Dockerfile's ${...} and each check's script are quoted as written
# Fails unless the sandbox image is built from pinned images only (IM-1), carries agentd-sandbox at
# cma-sandbox-worker's path with Anthropic's script beside it (IM-2), and runs, as the worker user on a read-only
# root, each runtime and tool of live's cloud sandboxes (IM-7).
#   image/sandbox/check.sh agentd-sandbox:ci
set -eu
image="$1"
dockerfile="$(dirname "$0")/Dockerfile"
fail() { echo "FAIL: $1" >&2; exit 1; }

arg() { sed -n "s/^ARG $1=//p" "$dockerfile"; }
arg BASE | grep -Eq '^ubuntu:24\.04@sha256:[0-9a-f]{64}$' || fail "the base is not Ubuntu 24.04 pinned by digest"
arg UBUNTU_SNAPSHOT | grep -Eq '^[0-9]{8}T[0-9]{6}Z$' || fail "Ubuntu's packages are not pinned to a snapshot"
arg CMA_SANDBOX | grep -Eq '^us-docker\.pkg\.dev/anthropic-public-registry/sandboxes/cma-sandbox:[^@]+@sha256:[0-9a-f]{64}$' ||
	fail "Anthropic's cma-sandbox is not pinned by digest"
arg GO_IMAGE | grep -Eq '^golang:[^@]+@sha256:[0-9a-f]{64}$' || fail "agentd-sandbox's Go image is not pinned by digest"
grep '^FROM' "$dockerfile" | grep -Ev -e '^FROM (--platform=\$BUILDPLATFORM )?\$\{(BASE|CMA_SANDBOX|GO_IMAGE)\}( AS [a-z]+)?$' \
	-e '^FROM scratch AS no-proxy-ca$' -e '^FROM no-proxy-ca AS proxy-ca$' && fail "a FROM other than a pinned image"

# Each check runs as the chart runs the worker: uid 1001 on a read-only root, with the workspace and /tmp writable.
run() {
	docker run --rm --read-only --tmpfs /tmp:exec --tmpfs /workspace:uid=1001,gid=1000,exec --entrypoint bash "$image" \
		-euo pipefail -c "$2" >/dev/null || fail "$1"
}
run "the image does not run as uid 1001 in group 1000" '[ "$(id -u):$(id -g)" = 1001:1000 ]'
# agentd-sandbox, a static binary rather than a script, sits at cma-sandbox-worker's path.
run "agentd-sandbox is not at cma-sandbox-worker's path, or Anthropic's scripts or ant are missing" \
	'[ -s /usr/local/bin/cma-sandbox-worker-anthropic ] && [ -x /usr/local/bin/cma-sandbox-fetch ] &&
	 [ "$(head -c 4 /usr/local/bin/cma-sandbox-worker | tail -c 3)" = ELF ] && ant --version && nc -h 2>&1 | grep -q -- -z'
run "Python 3.10 to 3.13, pip, uv, poetry or python3's libraries" \
	'for v in 3.10 3.11 3.12 3.13; do "python$v" -c "import ssl, sqlite3"; "pip$v" --version; done
	 python3 --version | grep -q "^Python 3\.12\."
	 python3 -c "import numpy, pandas, matplotlib, openpyxl, docx, pptx, pypdf, playwright"
	 uv --version && poetry --version'
run "Node 20, 21 or 22 (default), npm, yarn, pnpm or bun" \
	'node --version | grep -q "^v22\."; node20 --version | grep -q "^v20\."; node21 --version | grep -q "^v21\."
	 npm --version && yarn --version && pnpm --version && bun --version'
run "Go 1.24 (default) or 1.25" 'go version | grep -q " go1\.24\."; go1.25 version | grep -q " go1\.25\."'
run "Rust" 'rustc --version && cargo --version && cargo fmt --version && cargo clippy --version'
run "Java 21, Maven or Gradle" 'java -version 2>&1 | grep -q "\"21\."; mvn --version && gradle --version'
run "Ruby 3.1, 3.2 or 3.3 (default), gem or bundler" \
	'ruby --version | grep -q "^ruby 3\.3\."; ruby3.1 --version | grep -q "^ruby 3\.1\."; ruby3.2 --version | grep -q "^ruby 3\.2\."
	 gem --version && bundle --version'
run "PHP 8.3 or composer" 'php --version | grep -q "^PHP 8\.3\."; composer --version'
run "GCC 13, Clang, make, CMake or Ninja" 'gcc --version | grep -q " 13\."; clang --version && make --version && cmake --version && ninja --version'
run "a tool of the reference is missing" \
	'for t in git curl wget jq yq tar zip tmux rg ffmpeg convert pandoc soffice pdftotext qpdf tesseract pdflatex xelatex \
	          psql pg_ctlcluster redis-server sqlite3; do command -v "$t"; done'
run "LibreOffice does not convert a document, or poppler cannot read it" \
	'echo agentd > /tmp/a.txt && soffice --headless --convert-to pdf --outdir /tmp /tmp/a.txt && pdftotext /tmp/a.pdf - | grep -q agentd'
run "Playwright's Chromium does not render a page" \
	'python3 -c "from playwright.sync_api import sync_playwright
with sync_playwright() as p:
    b = p.chromium.launch(); pg = b.new_page(); pg.set_content(\"<p>agentd</p>\"); assert pg.inner_text(\"p\") == \"agentd\"; b.close()"'
echo "sandbox image: ok"
