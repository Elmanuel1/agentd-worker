# agentd's sandbox image: Ubuntu 24.04 with the runtimes, libraries and tools live's cloud sandboxes ship
# (https://platform.claude.com/docs/en/managed-agents/cloud-sandboxes-reference), and what Anthropic's cma-sandbox
# image gives the cma-sandboxes chart: its `ant` CLI, its fetch and worker scripts with their notices, the users the
# chart's SandboxTemplate runs as, and its CA filter. agentd-sandbox, a static Go binary, sits at
# cma-sandbox-worker's path because the chart fixes the worker's command: it runs the relay to the pair proxy, stages
# a cloud session's files, saves its outputs, and runs Anthropic's script, kept as cma-sandbox-worker-anthropic.
# Build from the repository root (Dockerfile.dockerignore keeps the context small):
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
# Everything is pinned: images by digest, Ubuntu's packages by an archive snapshot, each download by its SHA-256
# per architecture, Python's libraries by python-requirements.txt's hashes, the CPython builds by uv's release, and
# Playwright's Chromium by Playwright's version. Bump a version and its checksums together. Read 2026-12-13.
# Docker is the one tool of the reference left out: it needs a daemon the sandbox cannot run.
ARG BASE=ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391
ARG UBUNTU_SNAPSHOT=20261212T000000Z
# cma-sandbox 0.1.2, whose ant 2.16.0 also downloads a coordinator's sub-agents' skills.
ARG CMA_SANDBOX=us-docker.pkg.dev/anthropic-public-registry/sandboxes/cma-sandbox:0.1.2@sha256:963388a0b9ea5664c59e6d5c515ae2a968330905331d2d047933f0cc9f2b1b5e
ARG GO_IMAGE=golang:1.27.5@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb

FROM ${CMA_SANDBOX} AS anthropic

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

# Toolchains that come as release archives, each checked against its published SHA-256.
FROM ${BASE} AS downloads
ARG TARGETARCH UBUNTU_SNAPSHOT
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
COPY image/sandbox/apt-install.sh image/sandbox/download.sh /usr/local/sbin/
RUN apt-install.sh ca-certificates curl unzip xz-utils
# pick AMD64 ARM64 prints the one for this build's architecture.
RUN printf '#!/bin/sh\n[ "$TARGETARCH" = amd64 ] && echo "$1" || echo "$2"\n' >/usr/local/sbin/pick && chmod 755 /usr/local/sbin/pick

ARG GO_DEFAULT=1.24.13 \
    GO_DEFAULT_SHA256_AMD64=1fc94b57134d51669c72173ad5d49fd62afb0f1db9bf3f798fd98ee423f8d730 \
    GO_DEFAULT_SHA256_ARM64=74d97be1cc3a474129590c67ebf748a96e72d9f3a2b6fef3ed3275de591d49b3 \
    GO_NEXT=1.25.14 \
    GO_NEXT_SHA256_AMD64=a21ae5633a269bcd7e90cf767e48225633795e99d831742cbf3397064fee7712 \
    GO_NEXT_SHA256_ARM64=9bf234ea70ffec9347fdf6b22ce4add51717d3386a38a441e8c8743fceb5eaee
RUN for go in "go $GO_DEFAULT $(pick $GO_DEFAULT_SHA256_AMD64 $GO_DEFAULT_SHA256_ARM64)" \
              "go1.25 $GO_NEXT $(pick $GO_NEXT_SHA256_AMD64 $GO_NEXT_SHA256_ARM64)"; do \
      read -r dir v sum <<<"$go"; \
      download.sh "https://go.dev/dl/go$v.linux-$TARGETARCH.tar.gz" "$sum" /tmp/go.tgz; \
      mkdir "/usr/local/$dir" && tar -xzf /tmp/go.tgz -C "/usr/local/$dir" --strip-components=1 && rm /tmp/go.tgz; \
    done

ARG NODE20=v20.20.2 \
    NODE20_SHA256_AMD64=df770b2a6f130ed8627c9782c988fda9669fa23898329a61a871e32f965e007d \
    NODE20_SHA256_ARM64=73093db209e4e9e09dd7d15a47aeaab1b74833830df03efa5f942a1122c5fa71 \
    NODE21=v21.7.3 \
    NODE21_SHA256_AMD64=19e17a77e59044de169cd19be3f3bccae686982fba022f9634421b44724ee90c \
    NODE21_SHA256_ARM64=d48a76d02c5940a6dc0738bc0af22551d15cb58b30a5ddddb54fe6e00021f3c1 \
    NODE22=v22.24.0 \
    NODE22_SHA256_AMD64=d97f6cf3dcda8aac8401ffc168b0e6b6debb387a10816752e40e4bc88de33fa2 \
    NODE22_SHA256_ARM64=2c80687029b236cb3db838be270e061391b6cee0bf32ac9aa303a3f15c405152 \
    YARN=1.22.22 \
    PNPM=12.29.0
RUN for node in "20 $NODE20 $(pick $NODE20_SHA256_AMD64 $NODE20_SHA256_ARM64)" \
                "21 $NODE21 $(pick $NODE21_SHA256_AMD64 $NODE21_SHA256_ARM64)" \
                "22 $NODE22 $(pick $NODE22_SHA256_AMD64 $NODE22_SHA256_ARM64)"; do \
      read -r major v sum <<<"$node"; \
      download.sh "https://nodejs.org/dist/$v/node-$v-linux-$(pick x64 arm64).tar.xz" "$sum" /tmp/node.txz; \
      mkdir -p "/opt/node/$major" && tar -xJf /tmp/node.txz -C "/opt/node/$major" --strip-components=1 && rm /tmp/node.txz; \
    done; \
    PATH="/opt/node/22/bin:$PATH" npm install -g --no-fund --no-audit "yarn@$YARN" "pnpm@$PNPM"; \
    rm -rf /root/.npm

ARG BUN=bun-v1.4.5 \
    BUN_SHA256_AMD64=dcb23a18a1c2fff12d57bcef696dbbb42eb67fde29f43816ecb595459a24c463 \
    BUN_SHA256_ARM64=18656a3bf0ea5641f5796ae4213b75255579a70a0fded2f337933785568cdf84 \
    UV=0.13.15 \
    UV_SHA256_AMD64=0bfe1e1319fcf977189b2cae1e39de6525f9412714a580b5c6d209d03e7dceab \
    UV_SHA256_ARM64=9c7ffc5ef480251577f6388ef1c09b5d717a61df5b23bdbd03ebf63ee9102767 \
    YQ=v4.55.1 \
    YQ_SHA256_AMD64=6e92be74575f4a03255b0aff9f7fcba37071a26c955387d4f62ca21ed4e190e9 \
    YQ_SHA256_ARM64=69d0349df0e6b6bcedc7261d4672c09169505fbbbce277e4a20dcec8ee7580e9 \
    GRADLE=9.9.4 \
    GRADLE_SHA256=b2e9488498a2495d12f499d55c9a16fc48b1961ef051d384e13276e333de9f9b \
    COMPOSER=2.11.4 \
    COMPOSER_SHA256=564e8ef1c09f08d3e3244b652e61379ee5153a8ea014debce0490ac9f81ec8de \
    CA_FILTER_COMMIT=63b0bcfd320890e25eca199c6c0253b110868e7a \
    CA_FILTER_SHA256=e1f94aaf4fe389e7f4d0eac9c6241ea70852ce0a5de52e63b7a590c3fe9e900b
RUN mkdir -p /out/bin; \
    b=$(pick bun-linux-x64-baseline bun-linux-aarch64); \
    download.sh "https://github.com/oven-sh/bun/releases/download/$BUN/$b.zip" "$(pick $BUN_SHA256_AMD64 $BUN_SHA256_ARM64)" /tmp/bun.zip; \
    unzip -jq /tmp/bun.zip "$b/bun" -d /out/bin; \
    u=uv-$(pick x86_64 aarch64)-unknown-linux-gnu; \
    download.sh "https://github.com/astral-sh/uv/releases/download/$UV/$u.tar.gz" "$(pick $UV_SHA256_AMD64 $UV_SHA256_ARM64)" /tmp/uv.tgz; \
    tar -xzf /tmp/uv.tgz -C /out/bin --strip-components=1 "$u/uv" "$u/uvx"; \
    download.sh "https://github.com/mikefarah/yq/releases/download/$YQ/yq_linux_$TARGETARCH" "$(pick $YQ_SHA256_AMD64 $YQ_SHA256_ARM64)" /out/bin/yq; \
    download.sh "https://getcomposer.org/download/$COMPOSER/composer.phar" "$COMPOSER_SHA256" /out/bin/composer; \
    chmod 755 /out/bin/*; \
    download.sh "https://services.gradle.org/distributions/gradle-$GRADLE-bin.zip" "$GRADLE_SHA256" /tmp/gradle.zip; \
    unzip -q /tmp/gradle.zip -d /opt && mv "/opt/gradle-$GRADLE" /opt/gradle; \
    download.sh "https://raw.githubusercontent.com/anthropics/anthropic-cli/$CA_FILTER_COMMIT/sandboxes/image/ca-filter.sh" "$CA_FILTER_SHA256" /out/ca-filter.sh; \
    rm -f /tmp/*.zip /tmp/*.tgz

# rustup checks each component against the channel manifest's SHA-256.
ARG RUSTUP=1.29.3 \
    RUSTUP_SHA256_AMD64=b1c8cb14e30889e7e2999e6b69e62d9e9b9ffc0f4df8180564d306d9680e6c55 \
    RUSTUP_SHA256_ARM64=9f608c142e0e38a78957d0661ba1dfaf0b6fb37184cfaa4b9a0aa57af6184282 \
    RUST=1.100.1
RUN t=$(pick x86_64 aarch64)-unknown-linux-gnu; \
    download.sh "https://static.rust-lang.org/rustup/archive/$RUSTUP/$t/rustup-init" "$(pick $RUSTUP_SHA256_AMD64 $RUSTUP_SHA256_ARM64)" /tmp/rustup-init; \
    chmod 755 /tmp/rustup-init; \
    RUSTUP_HOME=/opt/rustup CARGO_HOME=/opt/cargo /tmp/rustup-init -y -q --no-modify-path --profile minimal \
      --default-toolchain "$RUST" --component rustfmt --component clippy; \
    rm /tmp/rustup-init

# Ruby 3.1 and 3.3 from source; Ubuntu's package is 3.2.
FROM ${BASE} AS ruby
ARG UBUNTU_SNAPSHOT \
    RUBY31=3.1.7 \
    RUBY31_SHA256=0556acd69f141ddace03fa5dd8d76e7ea0d8f5232edf012429579bcdaab30e7b \
    RUBY33=3.3.14 \
    RUBY33_SHA256=d0438ee291b0cacaf97c7a71df4c939d7f3265c8c2d1b8ffe27311f71fc680b0
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
COPY image/sandbox/apt-install.sh image/sandbox/download.sh /usr/local/sbin/
RUN apt-install.sh ca-certificates curl build-essential autoconf libssl-dev libyaml-dev zlib1g-dev libffi-dev \
      libreadline-dev libgdbm-dev
RUN for ruby in "$RUBY31 $RUBY31_SHA256" "$RUBY33 $RUBY33_SHA256"; do \
      read -r v sum <<<"$ruby"; \
      download.sh "https://cache.ruby-lang.org/pub/ruby/${v%.*}/ruby-$v.tar.gz" "$sum" /tmp/ruby.tgz; \
      mkdir /tmp/src && tar -xzf /tmp/ruby.tgz -C /tmp/src --strip-components=1; \
      (cd /tmp/src && ./configure -q --prefix="/opt/ruby/${v%.*}" --disable-install-doc && make -s -j"$(nproc)" && make -s install); \
      rm -rf /tmp/src /tmp/ruby.tgz; \
    done

# CPython 3.10 to 3.13 from uv's builds, python3 being 3.12 with the reference's libraries, poetry and Playwright.
FROM ${BASE} AS python
ARG UBUNTU_SNAPSHOT
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
COPY image/sandbox/apt-install.sh /usr/local/sbin/
RUN apt-install.sh ca-certificates
COPY --from=downloads /out/bin/uv /usr/local/bin/uv
ENV UV_PYTHON_INSTALL_DIR=/opt/python UV_PYTHON_PREFERENCE=only-managed UV_NO_CACHE=1
RUN uv python install --no-bin 3.10 3.11 3.12 3.13; \
    mkdir /opt/python/bin; \
    for v in 3.10 3.11 3.12 3.13; do \
      p=$(uv python find "$v"); \
      "$p" -m ensurepip >/dev/null; \
      ln -s "$p" "/opt/python/bin/python$v"; \
      ln -s "$(dirname "$p")/pip$v" "/opt/python/bin/pip$v"; \
    done
COPY image/sandbox/python-requirements.txt /tmp/
RUN p=$(readlink /opt/python/bin/python3.12); \
    uv pip install --python "$p" --break-system-packages --require-hashes -r /tmp/python-requirements.txt; \
    ln -s "$(dirname "$p")/poetry" /opt/python/bin/poetry; \
    PLAYWRIGHT_BROWSERS_PATH=/opt/pw-browsers "$p" -m playwright install chromium

FROM scratch AS no-proxy-ca
COPY image/sandbox/empty.crt /ca.crt

FROM no-proxy-ca AS proxy-ca

FROM ${BASE}
ARG TARGETARCH UBUNTU_SNAPSHOT
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
COPY image/sandbox/apt-install.sh /usr/local/sbin/
RUN apt-install.sh \
      ca-certificates curl wget git git-lfs jq ripgrep tmux tar zip unzip xz-utils bzip2 zstd file less procps \
      netcat-openbsd openssh-client rsync patch sqlite3 \
      build-essential clang cmake ninja-build pkg-config autoconf automake libtool libssl-dev libffi-dev zlib1g-dev \
      openjdk-21-jdk-headless maven \
      ruby ruby-dev ruby-bundler libyaml-0-2 libreadline8t64 libgdbm6t64 \
      php8.3-cli php8.3-curl php8.3-mbstring php8.3-xml php8.3-zip php8.3-sqlite3 php8.3-intl php8.3-bcmath php8.3-gd \
      ffmpeg imagemagick ghostscript pandoc poppler-utils qpdf tesseract-ocr tesseract-ocr-eng \
      libreoffice-writer-nogui libreoffice-calc-nogui libreoffice-impress-nogui fonts-dejavu-core fonts-liberation \
      texlive-latex-base texlive-latex-recommended texlive-latex-extra texlive-fonts-recommended texlive-xetex lmodern \
      postgresql-16 postgresql-client-16 redis-server
COPY --from=downloads /usr/local/go /usr/local/go
COPY --from=downloads /usr/local/go1.25 /usr/local/go1.25
COPY --from=downloads /opt/node /opt/node
COPY --from=downloads /opt/gradle /opt/gradle
COPY --from=downloads /opt/rustup /opt/rustup
COPY --from=downloads /opt/cargo/bin /opt/cargo/bin
COPY --from=downloads /out/bin/ /usr/local/bin/
COPY --from=ruby /opt/ruby /opt/ruby
COPY --from=python /opt/python /opt/python
COPY --from=python /opt/pw-browsers /opt/pw-browsers
COPY --from=anthropic /usr/local/bin/ant /usr/local/bin/cma-sandbox-fetch /usr/local/bin/
COPY --from=anthropic /usr/local/bin/cma-sandbox-worker /usr/local/bin/cma-sandbox-worker-anthropic
COPY --from=anthropic /usr/share/doc/cma-sandbox /usr/share/doc/cma-sandbox
# Chromium's shared libraries, from the same snapshot.
RUN /opt/python/bin/python3.12 -m playwright install-deps chromium && rm -rf /var/lib/apt/lists/*
# The default of each runtime that ships several: Python 3.12, Node 22, Go 1.24, Ruby 3.3.
RUN cd /usr/local/bin; \
    for v in 3.10 3.11 3.12 3.13; do ln -s "/opt/python/bin/python$v" "/opt/python/bin/pip$v" .; done; \
    ln -s python3.12 python3; ln -s python3.12 python; ln -s pip3.12 pip3; ln -s pip3.12 pip; \
    ln -s /opt/python/bin/poetry .; \
    for v in 20 21 22; do ln -s "/opt/node/$v/bin/node" "node$v"; done; \
    for t in node npm npx corepack yarn yarnpkg pnpm pnpx; do ln -s "/opt/node/22/bin/$t" .; done; \
    ln -s bun bunx; \
    ln -s /usr/local/go/bin/go /usr/local/go/bin/gofmt .; ln -s /usr/local/go1.25/bin/go go1.25; \
    ln -s /opt/gradle/bin/gradle .; \
    for t in ruby gem bundle bundler irb erb rake; do ln -s "/opt/ruby/3.3/bin/$t" .; done; \
    ln -s /opt/ruby/3.1/bin/ruby ruby3.1; ln -s /opt/ruby/3.3/bin/ruby ruby3.3
# uid 1000 is the fetch container and uid 1001 the worker, as the SandboxTemplate runs them; both are in group
# 1000, the template's fsGroup. Ubuntu's own user 1000 goes first.
RUN userdel --remove ubuntu; \
    groupadd -g 1000 cma && useradd -M -u 1000 -g cma -s /usr/sbin/nologin fetch && useradd -M -u 1001 -g cma worker; \
    mkdir -p /workspace && chown 1001:1000 /workspace
# Anthropic's filter removes four roots from the system store and fails on a directory in /etc/ssl/certs, so
# Java's keystore steps aside while it runs, then loses the same four. No step after this one installs a package,
# because an install can rebuild the store.
RUN --mount=type=bind,from=downloads,source=/out/ca-filter.sh,target=/tmp/ca-filter.sh \
    --mount=type=bind,source=image/sandbox/java-ca-filter.sh,target=/tmp/java-ca-filter.sh \
    mv /etc/ssl/certs/java /etc/ssl/java; \
    sh /tmp/ca-filter.sh / any agentd-sandbox 4; \
    mv /etc/ssl/java /etc/ssl/certs/java; \
    sh /tmp/java-ca-filter.sh /tmp/ca-filter.sh

ARG AGENTD_CLOUD=""
ENV AGENTD_CLOUD=${AGENTD_CLOUD} \
    LANG=C.UTF-8 \
    JAVA_HOME=/usr/lib/jvm/java-21-openjdk-${TARGETARCH} \
    RUSTUP_HOME=/opt/rustup \
    PLAYWRIGHT_BROWSERS_PATH=/opt/pw-browsers \
    PATH=/workspace/.local/bin:/workspace/.cargo/bin:/workspace/go/bin:/opt/cargo/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
COPY --from=proxy-ca /ca.crt /usr/local/share/agentd/proxy-ca.crt
COPY --from=agentd /out/agentd-sandbox /usr/local/bin/cma-sandbox-worker
# live's cloud mounts a session's files under /mnt/session.
COPY --chown=1001:1000 image/sandbox/session/ /mnt/session/
USER 1001
WORKDIR /workspace
ENV HOME=/workspace
