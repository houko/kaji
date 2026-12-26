#!/usr/bin/env bash
# Puts the tools of cloud node image layers on Ubuntu. The image build runs it to make the images, and the daemon runs the same file on a node that has to start from plain Ubuntu, so both have the same tools.
#
#   provision.sh versions LAYER...   print the current upstream version of every tool, as "tool version" lines
#   provision.sh install LAYER...    install the layers as root, in this order, and check what each tool reports
#   provision.sh seal                prepare the disk for an image; fails when it holds credentials
#
# Layers: base, and on top of it go, node, rust or python. install takes its versions from the file in KAJI_VERSIONS and asks upstream without one. KAJI_SEED is the home folder that gets what belongs to a user: /etc/skel, from which every new account is copied, unless the account exists already.
set -euo pipefail

fail() { echo "provision: $*" >&2; exit 1; }
get() { curl -fsSL --retry 5 --retry-all-errors --connect-timeout 20 --speed-limit 1000 --speed-time 60 "$@"; }

# The version in the address that a GitHub "latest release" link leads to; the API would limit how often it can be asked.
github_latest() {
  local url
  url=$(get -o /dev/null -w '%{url_effective}' "https://github.com/$1/releases/latest")
  [[ $url == */tag/* ]] || fail "no release of $1"
  url=${url##*/}
  echo "${url#v}"
}

npm_latest() { get "https://registry.npmjs.org/$1/latest" | json version; }

# json KEY prints the first text value of KEY. It keeps the script free of tools that plain Ubuntu lacks.
# shellcheck disable=SC2020 # each of the three characters becomes a line break
json() { tr ',{}' '\n\n\n' | sed -n "s/^[[:space:]]*\"$1\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p" | awk 'NR == 1'; }

agy_manifest() { get "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_$arch.json"; }

tools_of() {
  case "$1" in
    base) echo everyapi claude codex agy gh ;;
    go) echo go ;;
    node) echo node pnpm ;;
    rust) echo rustup rust ;;
    python) echo uv ;;
    *) fail "unknown layer $1" ;;
  esac
}

latest() {
  case "$1" in
    everyapi) get https://dl.everyapi.ai/latest | tr -d 'v[:space:]' ;;
    claude) npm_latest @anthropic-ai/claude-code ;;
    codex) npm_latest @openai/codex ;;
    agy) agy_manifest | json version ;;
    gh) github_latest cli/cli ;;
    go) get 'https://go.dev/dl/?mode=json' | json version | sed 's/^go//' ;;
    # The index lists the newest release first; "lts" is false for those that are not long-term.
    node) get https://nodejs.org/dist/index.json | awk '/"lts":"/ && !done { match($0, /"version":"v[^"]*/); print substr($0, RSTART + 12, RLENGTH - 12); done = 1 }' ;;
    pnpm) npm_latest pnpm ;;
    rustup) get https://static.rust-lang.org/rustup/release-stable.toml | awk -F"'" '/^version/ { print $2 }' ;;
    rust) get https://static.rust-lang.org/dist/channel-rust-stable.toml | awk -F'[" ]' '/^\[pkg\.rust\]/ { found = 1 } found && /^version/ && !done { print $4; done = 1 }' ;;
    uv) github_latest astral-sh/uv ;;
  esac
}

versions() {
  local layer tool version
  for layer in "$@"; do
    for tool in $(tools_of "$layer"); do
      version=$(latest "$tool") || fail "the current version of $tool could not be read"
      [[ $version =~ ^[0-9]+(\.[0-9]+)+$ ]] || fail "$tool has no usable version: '$version'"
      echo "$tool $version"
    done
  done
}

want() {
  local version
  version=$(awk -v tool="$1" '$1 == tool { print $2 }' "$KAJI_VERSIONS")
  [ -n "$version" ] || fail "$KAJI_VERSIONS has no version of $1"
  echo "$version"
}

apt() { DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=600 -o Acquire::Retries=5 "$@"; }

# download URL FILE ALGORITHM CHECKSUM
download() {
  get -o "$2" "$1"
  echo "$4  $2" | "$3sum" --check --status || fail "$1 does not have the published checksum"
}

# npm_package NAME VERSION FILE downloads a package without npm and checks it against the registry's checksum.
npm_package() {
  local integrity
  integrity=$(get "https://registry.npmjs.org/$1/$2" | json integrity)
  [[ $integrity == sha512-* ]] || fail "$1 $2 has no checksum"
  download "https://registry.npmjs.org/$1/-/${1##*/}-$2.tgz" "$3" sha512 "$(echo "${integrity#sha512-}" | base64 -d | od -An -v -tx1 | tr -d ' \n')"
}

install_tool() {
  local version
  version=$(want "$1")
  echo "provision: $1 $version"
  case "$1" in
    everyapi)
      get -o everyapi.sh https://dl.everyapi.ai/install.sh
      bash everyapi.sh --version "v$version" --prefix /usr/local --force
      ;;
    claude)
      npm_package "@anthropic-ai/claude-code-linux-$node_arch" "$version" claude.tgz
      tar -xzf claude.tgz package/claude
      install -m 0755 package/claude /usr/local/bin/claude
      # The program belongs to root, so its own updater could only fail. The next image brings the next version.
      install -d /etc/claude-code
      echo '{"env":{"DISABLE_AUTOUPDATER":"1"}}' >/etc/claude-code/managed-settings.json
      ;;
    codex)
      npm_package @openai/codex "$version-linux-$node_arch" codex.tgz
      rm -rf /usr/local/lib/codex
      install -d /usr/local/lib/codex
      tar -xzf codex.tgz -C /usr/local/lib/codex --strip-components=3 --no-same-owner "package/vendor/$cpu-unknown-linux-musl"
      ln -sf ../lib/codex/bin/codex /usr/local/bin/codex
      ;;
    agy)
      agy_manifest >agy.json
      # Only the current version can be downloaded.
      [ "$(json version <agy.json)" = "$version" ] || fail "agy $version was replaced by $(json version <agy.json) meanwhile; start again"
      download "$(json url <agy.json)" agy.tgz sha512 "$(json sha512 <agy.json)"
      tar -xzf agy.tgz antigravity
      install -m 0755 antigravity /usr/local/bin/agy
      ;;
    gh)
      get -o gh.sums "https://github.com/cli/cli/releases/download/v$version/gh_${version}_checksums.txt"
      download "https://github.com/cli/cli/releases/download/v$version/gh_${version}_linux_$arch.tar.gz" gh.tgz sha256 "$(awk -v file="gh_${version}_linux_$arch.tar.gz" '$2 == file { print $1 }' gh.sums)"
      tar -xzf gh.tgz
      install -m 0755 "gh_${version}_linux_$arch/bin/gh" /usr/local/bin/gh
      ;;
    go)
      download "https://dl.google.com/go/go$version.linux-$arch.tar.gz" go.tgz sha256 "$(get "https://dl.google.com/go/go$version.linux-$arch.tar.gz.sha256")"
      rm -rf /usr/local/go
      tar -xzf go.tgz -C /usr/local --no-same-owner
      ln -sf ../go/bin/go ../go/bin/gofmt /usr/local/bin/
      ;;
    node)
      get -o node.sums "https://nodejs.org/dist/v$version/SHASUMS256.txt"
      download "https://nodejs.org/dist/v$version/node-v$version-linux-$node_arch.tar.xz" node.txz sha256 "$(awk -v file="node-v$version-linux-$node_arch.tar.xz" '$2 == file { print $1 }' node.sums)"
      tar -xJf node.txz -C /usr/local --strip-components=1 --no-same-owner --exclude='*/CHANGELOG.md' --exclude='*/LICENSE' --exclude='*/README.md'
      ;;
    pnpm) npm install --global --no-fund --no-audit --no-update-notifier "pnpm@$version" ;;
    rustup)
      download "https://static.rust-lang.org/rustup/archive/$version/$cpu-unknown-linux-gnu/rustup-init" rustup-init sha256 "$(get "https://static.rust-lang.org/rustup/archive/$version/$cpu-unknown-linux-gnu/rustup-init.sha256" | awk '{ print $1 }')"
      chmod +x rustup-init
      as_seed ./rustup-init -y --no-modify-path --profile minimal --default-toolchain none
      ;;
    rust) as_seed "$KAJI_SEED/.cargo/bin/rustup" toolchain install "$version" --profile minimal --component clippy,rustfmt && as_seed "$KAJI_SEED/.cargo/bin/rustup" default "$version" ;;
    uv)
      download "https://github.com/astral-sh/uv/releases/download/$version/uv-$cpu-unknown-linux-gnu.tar.gz" uv.tgz sha256 "$(get "https://github.com/astral-sh/uv/releases/download/$version/uv-$cpu-unknown-linux-gnu.tar.gz.sha256" | awk '{ print $1 }')"
      tar -xzf uv.tgz --strip-components=1
      install -m 0755 uv uvx /usr/local/bin/
      ;;
  esac
}

# as_seed runs a command that installs into a home folder.
as_seed() { HOME=$KAJI_SEED CARGO_HOME=$KAJI_SEED/.cargo RUSTUP_HOME=$KAJI_SEED/.rustup "$@"; }

reported() {
  case "$1" in
    go) go version ;;
    rust) as_seed "$KAJI_SEED/.cargo/bin/rustc" --version ;;
    rustup) as_seed "$KAJI_SEED/.cargo/bin/rustup" --version 2>/dev/null ;;
    # Each writes to a home folder even for this, which must not end up in the image.
    *) HOME=$PWD/home "$1" --version ;;
  esac
}

check_tool() {
  local version output
  version=$(want "$1")
  output=$(reported "$1" </dev/null) || fail "$1 does not run"
  # As a whole number: 1.2.3 must not accept 1.2.30.
  grep -qE "(^|[^0-9.])${version//./\\.}([^0-9.]|\$)" <<<"$output" || fail "$1 should be $version but reports: $output"
}

install_layers() {
  [ "$(id -u)" = 0 ] || fail "install needs root"
  # shellcheck disable=SC1091
  [ "$(. /etc/os-release && echo "$ID")" = ubuntu ] || fail "the layers are for Ubuntu"
  local layer tool
  for layer in "$@"; do tools_of "$layer" >/dev/null; done
  apt update -q
  # What the script needs itself comes first, whatever the layer.
  apt install -qy --no-install-recommends ca-certificates curl xz-utils
  if [ -z "${KAJI_VERSIONS:-}" ]; then
    KAJI_VERSIONS=$PWD/versions
    versions "$@" >"$KAJI_VERSIONS"
  fi
  for layer in "$@"; do
    case "$layer" in
      base) apt install -qy --no-install-recommends build-essential git jq openssh-client pkg-config ripgrep unzip zip ;;
      # The official builds of Node are linked against it.
      node) apt install -qy --no-install-recommends libatomic1 ;;
      python) apt install -qy --no-install-recommends python3 python3-dev python3-pip python3-venv ;;
    esac
    for tool in $(tools_of "$layer"); do
      install_tool "$tool"
      check_tool "$tool"
    done
  done
  # An account that exists already owns what was put into its home folder.
  if [ "$KAJI_SEED" != /etc/skel ]; then
    chown -R --reference="$KAJI_SEED" "$KAJI_SEED"/.cargo "$KAJI_SEED"/.rustup 2>/dev/null || true
  fi
  # What the disk holds, for people and for the next layer.
  for layer in "$@"; do
    for tool in $(tools_of "$layer"); do echo "$layer $tool $(want "$tool")"; done
  done >>/etc/kaji-image
}

# seal removes what belongs to the machine that built the image. An image is copied to every node and may be shared, so it must not hold anything that signs in anywhere.
seal() {
  [ "$(id -u)" = 0 ] || fail "seal needs root"
  local home file
  apt clean
  rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/*
  for home in /root /etc/skel /home/*; do
    [ -d "$home" ] || continue
    for file in .config/everyapi .config/gh .config/gcloud .aws .claude .claude.json .codex .gemini .git-credentials .netrc .npmrc .docker/config.json .cargo/credentials.toml; do
      [ ! -e "$home/$file" ] || fail "$home/$file could hold credentials and must not be in an image"
    done
    rm -rf "$home"/.ssh "$home"/.bash_history "$home"/.cache
  done
  rm -f /etc/ssh/ssh_host_*
  # The node gets its own account, keys and machine ID when cloud-init runs again.
  if command -v cloud-init >/dev/null; then cloud-init clean --logs --machine-id; fi
  sync
}

# A function, so that the shell has read the whole file before it starts.
main() {
  case "$(uname -m)" in
    x86_64) arch=amd64 cpu=x86_64 node_arch=x64 ;;
    aarch64 | arm64) arch=arm64 cpu=aarch64 node_arch=arm64 ;;
    *) fail "no tools for $(uname -m)" ;;
  esac
  KAJI_SEED=${KAJI_SEED:-/etc/skel}

  local command=${1:-}
  [ $# -eq 0 ] || shift
  case "$command" in
    versions | install)
      [ $# -gt 0 ] || fail "name a layer"
      if [ "$command" = versions ]; then versions "$@"; exit; fi
      [ -z "${KAJI_VERSIONS:-}" ] || KAJI_VERSIONS=$(realpath "$KAJI_VERSIONS")
      work=$(mktemp -d)
      trap 'rm -rf "$work"' EXIT
      cd "$work"
      mkdir home
      install_layers "$@"
      ;;
    seal) seal ;;
    *) fail "usage: provision.sh versions|install LAYER... | seal" ;;
  esac
}

main "$@"
