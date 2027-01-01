#!/bin/sh
# Downloads URL to FILE, retrying a failed fetch, and fails unless FILE's SHA-256 is SUM.
#   download.sh URL SUM FILE
set -eu
curl -fsSL --retry 6 --retry-delay 10 --retry-all-errors -o "$3" "$1"
echo "$2  $3" | sha256sum -c -
