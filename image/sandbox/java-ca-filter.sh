#!/bin/sh
# Removes from Java's trust store the roots that Anthropic's ca-filter.sh removes from the system store, matched
# by the SHA-256 fingerprints that script lists, and fails if one is left.
#   java-ca-filter.sh ca-filter.sh
set -eu
store=/etc/ssl/certs/java/cacerts
list() { keytool -list -v -keystore "$store" -storepass changeit |
	awk '/^Alias name: / { a = substr($0, 13) } /^[ \t]*SHA256: / { gsub(":", "", $2); print tolower($2) " " a }'; }
fps=$(grep -oE '[0-9a-f]{64}' "$1" | sort -u)
list | while read -r fp alias; do
	if echo "$fps" | grep -qx "$fp"; then
		keytool -delete -alias "$alias" -keystore "$store" -storepass changeit -noprompt
		echo "java-ca-filter: removed $alias"
	fi
done
if list | cut -d' ' -f1 | grep -qxF "$fps"; then echo "java-ca-filter: $store still holds one of the roots" >&2; exit 1; fi
