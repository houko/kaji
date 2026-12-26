#!/usr/bin/env bash
# Installs the tools of a Kaji cloud node, as layers: "base" and one per language. The image build (deploy/node-image) and the first start of every node run this same script, so an image only saves time.
#
#   toolchain.sh install LAYER...   install what this script has not installed yet; needs root
#   toolchain.sh check LAYER...     run every tool and print its version
#   toolchain.sh latest LAYER...    print the versions that install would get now
#
# It installs for all users, checks every download against its publisher's checksum, and takes no credentials. A tool that fails does not stop the others: the script prints "missing: TOOL" for it and ends with status 1.
set -uo pipefail

LAYERS="base go node rust python"
STAMPS=/usr/local/share/kaji-toolchain
export DEBIAN_FRONTEND=noninteractive

die() { echo "$*" >&2; exit 2; }

tools_of() {
	case "$1" in
	base) echo "system gh everyapi claude codex agy" ;;
	go) echo "go" ;;
	node) echo "node pnpm" ;;
	rust) echo "rust" ;;
	python) echo "python uv" ;;
	*) die "unknown layer $1; choose from $LAYERS" ;;
	esac
}

case "$(uname -m)" in
x86_64) GO_ARCH=amd64 NODE_ARCH=x64 GNU_ARCH=x86_64 ;;
aarch64 | arm64) GO_ARCH=arm64 NODE_ARCH=arm64 GNU_ARCH=aarch64 ;;
*) die "there are no tools for $(uname -m)" ;;
esac

get() { curl -fsSL --proto '=https' --proto-redir '=https' --retry 4 --retry-all-errors --connect-timeout 15 "$@"; }

# json FILTER reads one value from standard input.
json() { jq -er "$1"; }

# fetch URL FILE SUM checks a download by its SHA-256 or SHA-512, whichever the length of SUM tells.
fetch() {
	local tool=sha256sum
	[ ${#3} -eq 128 ] && tool=sha512sum
	case ${#3} in 64 | 128) ;; *) echo "there is no checksum for $1" >&2; return 1 ;; esac
	get -o "$2" "$1" && echo "$3  $2" | $tool -c --status || { echo "$1 does not match its checksum" >&2; return 1; }
}

apt_get() { apt-get -o DPkg::Lock::Timeout=300 -o Acquire::Retries=3 -qq "$@" >/dev/null; }

github_latest() {
	local url
	url=$(get -I -o /dev/null -w '%{url_effective}' "https://github.com/$1/releases/latest") && echo "${url##*/}"
}

node_latest() { get https://nodejs.org/dist/index.json | json '[.[] | select(.lts)][0].version'; }
rust_latest() { get https://static.rust-lang.org/dist/channel-rust-stable.toml | awk '/^\[/ {found = $0 == "[pkg.rust]"} found && /^version/ {gsub(/"/, "", $3); print $3}'; }
agy_manifest() { get "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_$GO_ARCH.json"; }

latest_of() {
	case "$1" in
	system | python) . /etc/os-release && echo "$PRETTY_NAME" ;;
	gh) github_latest cli/cli ;;
	everyapi) get https://dl.everyapi.ai/latest ;;
	claude) get https://downloads.claude.ai/claude-code-releases/latest ;;
	codex) get https://releases.openai.com/codex/channels/latest | json .tag_name ;;
	agy) agy_manifest | json .version ;;
	go) get 'https://go.dev/VERSION?m=text' | head -n 1 ;;
	node) node_latest ;;
	pnpm) get https://registry.npmjs.org/pnpm/latest | json .version ;;
	rust) rust_latest ;;
	uv) github_latest astral-sh/uv ;;
	esac
}

# The install_* functions run in an empty temporary folder.

install_system() {
	apt_get update && apt_get install build-essential ca-certificates curl file git git-lfs gnupg jq openssh-client pkg-config ripgrep rsync unzip xz-utils zip
}

install_gh() {
	local keyring=/etc/apt/keyrings/githubcli-archive-keyring.gpg
	mkdir -p -m 755 /etc/apt/keyrings && get -o "$keyring" https://cli.github.com/packages/githubcli-archive-keyring.gpg && chmod 644 "$keyring" &&
		echo "deb [arch=$(dpkg --print-architecture) signed-by=$keyring] https://cli.github.com/packages stable main" >/etc/apt/sources.list.d/github-cli.list &&
		apt_get update && apt_get install gh
}

install_everyapi() { get -o install.sh https://dl.everyapi.ai/install.sh && bash install.sh --prefix /usr/local; }

install_claude() {
	local base=https://downloads.claude.ai/claude-code-releases version sum
	version=$(get $base/latest) && sum=$(get "$base/$version/manifest.json" | json ".platforms[\"linux-$NODE_ARCH\"].checksum") &&
		fetch "$base/$version/linux-$NODE_ARCH/claude" claude "$sum" && install -m 755 claude /usr/local/bin/claude
}

install_codex() {
	# CODEX_HOME is where this installer keeps the program, not the settings of the users who run it.
	get -o install.sh https://chatgpt.com/codex/install.sh && HOME=$PWD CODEX_NON_INTERACTIVE=true CODEX_HOME=/usr/local/lib/codex CODEX_INSTALL_DIR=/usr/local/bin sh install.sh </dev/null && chmod -R a+rX /usr/local/lib/codex
}

install_agy() {
	local manifest
	manifest=$(agy_manifest) && fetch "$(json .url <<<"$manifest")" agy.tar.gz "$(json .sha512 <<<"$manifest")" && tar -xzf agy.tar.gz &&
		install -m 755 "$(find . -type f \( -name agy -o -name antigravity \) | head -n 1)" /usr/local/bin/agy
}

install_go() {
	local version file sum
	version=$(latest_of go) && file="$version.linux-$GO_ARCH.tar.gz" && sum=$(get "https://dl.google.com/go/$file.sha256") &&
		fetch "https://dl.google.com/go/$file" "$file" "$sum" && rm -rf /usr/local/go && tar -C /usr/local -xzf "$file" && ln -sf /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/
}

install_node() {
	local version name sum
	version=$(node_latest) && name="node-$version-linux-$NODE_ARCH" && sum=$(get "https://nodejs.org/dist/$version/SHASUMS256.txt" | awk -v f="$name.tar.xz" '$2 == f {print $1}') &&
		fetch "https://nodejs.org/dist/$version/$name.tar.xz" node.tar.xz "$sum" && rm -rf /usr/local/node && tar -xJf node.tar.xz --no-same-owner && mv "$name" /usr/local/node &&
		ln -sf /usr/local/node/bin/node /usr/local/node/bin/npm /usr/local/node/bin/npx /usr/local/bin/
}

install_pnpm() { npm install --global --prefix /usr/local --no-fund --no-audit --loglevel error pnpm; }

install_rust() {
	local version name sum
	version=$(rust_latest) && name="rust-$version-$GNU_ARCH-unknown-linux-gnu" && sum=$(get "https://static.rust-lang.org/dist/$name.tar.xz.sha256" | cut -d ' ' -f 1) &&
		fetch "https://static.rust-lang.org/dist/$name.tar.xz" rust.tar.xz "$sum" && tar -xJf rust.tar.xz && "$name/install.sh" --prefix=/usr/local --without=rust-docs,rust-docs-json-preview >/dev/null
}

install_python() { apt_get update && apt_get install python3 python3-dev python3-pip python3-venv; }

install_uv() {
	local version name="uv-$GNU_ARCH-unknown-linux-gnu" base sum
	version=$(latest_of uv) && base="https://github.com/astral-sh/uv/releases/download/$version" && sum=$(get "$base/$name.tar.gz.sha256" | cut -d ' ' -f 1) &&
		fetch "$base/$name.tar.gz" uv.tar.gz "$sum" && tar -xzf uv.tar.gz && install -m 755 "$name/uv" "$name/uvx" /usr/local/bin/
}

check_of() {
	case "$1" in
	system) gcc --version && git --version && jq --version && rg --version ;;
	go) go version ;;
	rust) rustc --version && cargo --version ;;
	python) python3 --version ;;
	*) "$1" --version ;;
	esac </dev/null 2>&1
}

install_tool() (
	dir=$(mktemp -d) && cd "$dir" || exit 1
	trap 'rm -rf "$dir"' EXIT
	# npm and the installers must not read what lies in the caller's folder.
	"install_$1" >&2 && cd / && version=$(check_of "$1") && mkdir -p "$STAMPS" && head -n 1 <<<"$version" >"$STAMPS/$1"
)

mode=${1:-}
[ $# -ge 2 ] || die "usage: $0 install|check|latest LAYER..."
shift
tools=
for layer in "$@"; do
	tools="$tools $(tools_of "$layer")" || exit 2
done
failed=0
case "$mode" in
install)
	[ "$(id -u)" -eq 0 ] || die "installing needs root"
	umask 022
	for tool in $tools; do
		[ -e "$STAMPS/$tool" ] && continue
		echo "installing $tool" >&2
		install_tool "$tool" || install_tool "$tool" || { echo "missing: $tool"; failed=1; }
	done
	;;
check)
	for tool in $tools; do
		if version=$(check_of "$tool"); then echo "$tool: $(head -n 1 <<<"$version")"; else echo "missing: $tool"; failed=1; fi
	done
	;;
latest)
	for tool in $tools; do
		if version=$(latest_of "$tool") && [ -n "$version" ]; then echo "$tool: $version"; else echo "missing: $tool"; failed=1; fi
	done
	;;
*) die "unknown mode $mode" ;;
esac
exit $failed
