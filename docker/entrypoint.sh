#!/usr/bin/env bash
# Prepares mounted volumes as root, then runs the Kaji daemon (or a given command) as the non-root `kaji` user.
set -euo pipefail

: "${HOME:=/home/kaji}"
: "${KAJI_HOME:=${HOME}/.kaji}"
: "${KAJI_LISTEN:=0.0.0.0:6767}"
: "${KAJI_WEB_UI_ENABLED:=true}"
: "${CLAUDE_CONFIG_DIR:=${HOME}/.claude}"
: "${CODEX_HOME:=${HOME}/.codex}"
: "${XDG_CONFIG_HOME:=${HOME}/.config}"
: "${XDG_DATA_HOME:=${HOME}/.local/share}"
: "${XDG_STATE_HOME:=${HOME}/.local/state}"
: "${XDG_CACHE_HOME:=${HOME}/.cache}"
export HOME KAJI_HOME KAJI_LISTEN KAJI_WEB_UI_ENABLED CLAUDE_CONFIG_DIR CODEX_HOME XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME XDG_CACHE_HOME

# A bind mount that Docker created is owned by root; hand it to kaji so the daemon can write its state.
ensure_dir() {
  local dir="$1"
  mkdir -p "$dir"
  if [[ "$(id -u)" == "0" && "$(stat -c %u "$dir")" == "0" ]]; then
    chown kaji:kaji "$dir"
  fi
}

for dir in "$HOME" "$KAJI_HOME" "$CLAUDE_CONFIG_DIR" "$CODEX_HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME" "$XDG_CACHE_HOME"; do
  ensure_dir "$dir"
done

run() {
  if [[ "$(id -u)" == "0" ]]; then
    exec gosu kaji "$@"
  fi
  exec "$@"
}

if [[ "$#" -gt 0 ]]; then
  run "$@"
fi

if [[ -z "${KAJI_PASSWORD:-}" ]]; then
  {
    echo "[kaji] WARNING: KAJI_PASSWORD is not set."
    echo "[kaji] The daemon accepts unauthenticated control connections from any client that can reach it."
    echo "[kaji] Set KAJI_PASSWORD for any published port or network-reachable deployment."
  } >&2
fi

echo "[kaji] starting daemon on ${KAJI_LISTEN} with web UI ${KAJI_WEB_UI_ENABLED}"
run kaji daemon run
