# syntax=docker/dockerfile:1

# Kaji daemon with its bundled web UI, for servers, VMs, NAS and homelab boxes.
#
# Build from the repository root:
#   docker build -f docker/Dockerfile -t kaji .
#
# The daemon runs as the non-root `kaji` user on 0.0.0.0:6767 and serves the web UI at that origin. Set KAJI_PASSWORD for any published port. Agent CLIs are not included: add them in a derived image (see docker/Dockerfile.agents.example).

ARG GO_IMAGE=golang:1.27-bookworm
ARG BASE_IMAGE=debian:bookworm-slim

# The NSGo web build (WebAssembly) is the same for every image platform.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS web
WORKDIR /src
COPY go.work ./
COPY apps/kaji/go.mod apps/kaji/go.sum ./apps/kaji/
COPY apps/kaji/third_party/nsgo-onegit/go.mod ./apps/kaji/third_party/nsgo-onegit/
COPY apps/cli/go.mod apps/cli/go.sum ./apps/cli/
COPY packages/protocol/go.mod packages/protocol/go.sum ./packages/protocol/
COPY packages/sshtunnel/go.mod packages/sshtunnel/go.sum ./packages/sshtunnel/
COPY packages/relay/go.mod packages/relay/go.sum ./packages/relay/
COPY packages/client/go.mod packages/client/go.sum ./packages/client/
COPY packages/daemon/go.mod packages/daemon/go.sum ./packages/daemon/
RUN for mod in packages/protocol packages/sshtunnel packages/relay packages/client packages/daemon apps/cli apps/kaji; do \
      (cd "$mod" && go mod download); \
    done
COPY . .
RUN set -eux; \
    go tool nsgo build -target web -installers=false -output /tmp/web-out apps/kaji; \
    mkdir -p /webui; \
    cp -R /tmp/web-out/Kaji-*-web/. /webui/; \
    test -f /webui/index.html

# The daemon binary with the web build embedded (-tags webui), cross-compiled for the image platform.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS daemon
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.work ./
COPY apps/kaji/go.mod apps/kaji/go.sum ./apps/kaji/
COPY apps/kaji/third_party/nsgo-onegit/go.mod ./apps/kaji/third_party/nsgo-onegit/
COPY apps/cli/go.mod apps/cli/go.sum ./apps/cli/
COPY packages/protocol/go.mod packages/protocol/go.sum ./packages/protocol/
COPY packages/sshtunnel/go.mod packages/sshtunnel/go.sum ./packages/sshtunnel/
COPY packages/relay/go.mod packages/relay/go.sum ./packages/relay/
COPY packages/client/go.mod packages/client/go.sum ./packages/client/
COPY packages/daemon/go.mod packages/daemon/go.sum ./packages/daemon/
RUN for mod in packages/protocol packages/sshtunnel packages/relay packages/client packages/daemon apps/cli; do \
      (cd "$mod" && go mod download); \
    done
COPY . .
COPY --from=web /webui ./apps/cli/webui
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -tags webui -ldflags="-s -w" -o /out/kaji ./apps/cli

FROM ${BASE_IMAGE}

ENV HOME=/home/kaji \
    KAJI_HOME=/home/kaji/.kaji \
    KAJI_LISTEN=0.0.0.0:6767 \
    KAJI_WEB_UI_ENABLED=true \
    CLAUDE_CONFIG_DIR=/home/kaji/.claude \
    CODEX_HOME=/home/kaji/.codex \
    XDG_CONFIG_HOME=/home/kaji/.config \
    XDG_DATA_HOME=/home/kaji/.local/share \
    XDG_STATE_HOME=/home/kaji/.local/state \
    XDG_CACHE_HOME=/home/kaji/.cache

RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
      bash \
      ca-certificates \
      curl \
      git \
      gosu \
      openssh-client \
      procps \
      tini; \
    rm -rf /var/lib/apt/lists/*

RUN set -eux; \
    groupadd --gid 1000 kaji; \
    useradd --uid 1000 --gid kaji --create-home --home-dir /home/kaji --shell /bin/bash kaji; \
    mkdir -p /workspace "$KAJI_HOME" "$CLAUDE_CONFIG_DIR" "$CODEX_HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME" "$XDG_CACHE_HOME"; \
    chown -R kaji:kaji /home/kaji /workspace

COPY --from=daemon /out/kaji /usr/local/bin/kaji
COPY docker/entrypoint.sh /usr/local/bin/kaji-docker-entrypoint
RUN chmod +x /usr/local/bin/kaji-docker-entrypoint

WORKDIR /workspace
EXPOSE 6767
VOLUME ["/home/kaji"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD sh -c 'curl -fsS "http://127.0.0.1:${KAJI_LISTEN##*:}/health" >/dev/null'

ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/kaji-docker-entrypoint"]
