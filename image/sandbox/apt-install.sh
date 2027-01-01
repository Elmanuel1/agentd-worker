#!/bin/sh
# Installs Ubuntu packages as the archive stood at UBUNTU_SNAPSHOT, without recommended packages.
#   UBUNTU_SNAPSHOT=20261212T000000Z apt-install.sh PACKAGE...
set -eu
: "${UBUNTU_SNAPSHOT:?}"
printf 'APT::Snapshot "%s";\nAcquire::Retries "5";\nAPT::Install-Recommends "false";\n' "$UBUNTU_SNAPSHOT" \
	>/etc/apt/apt.conf.d/50agentd-snapshot
apt-get update -q
DEBIAN_FRONTEND=noninteractive apt-get install -y -q "$@"
rm -rf /var/lib/apt/lists/*
