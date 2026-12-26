# Kaji remote bootstrap, streamed over `ssh <host> bash -s -- <args>` (Cindy bootstrap-script.ts, VS Code Remote-SSH). One stdout line per event:
#   PROGRESS <message>
#   READY <version>
#   ERROR <code> <detail>
# Arguments: <version> <daemon-port> <source> <arg1> <arg2> <service> <restart> <rollback>
#   source "stdin": arg1 is the byte size and arg2 the SHA-256 of the kaji binary that follows this script on stdin.
#   source "url":   arg1 is the download URL and arg2 the checksum URL (may be empty).
#   source "none":  the binary for <version> is already installed.
#   service "1" runs the daemon as a launchd/systemd user service; restart "1" stops the running daemon first unless that interrupts work, "force" stops it regardless.
#   rollback is the version started again when the new one does not come up (may be empty).
# Everything runs inside main, which bash parses in full before it reads the streamed binary.
set -u

main() {
	version=$1 port=$2 source=$3 arg1=${4:-} arg2=${5:-} service=${6:-0} restart=${7:-0} rollback=${8:-}
	root="$HOME/.kaji"
	dir="$root/server/$version"
	bin="$dir/kaji"
	link="$root/bin/kaji"
	# The daemon of this host is meant, whichever one the user's shell points kaji at.
	unset KAJI_HOST

	case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) fail unsupported_platform "$(uname -sm)" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail unsupported_platform "$(uname -sm)" ;;
	esac

	mkdir -p "$dir" "$root/bin" || fail install_failed "cannot create $dir"
	tmp="$bin.tmp.$$"
	case "$source" in
	stdin)
		emit PROGRESS "Receiving kaji $version ($os/$arch)"
		head -c "$arg1" >"$tmp" || fail install_failed "cannot write $tmp"
		got=$(wc -c <"$tmp" | tr -d ' ')
		[ "$got" = "$arg1" ] || fail install_failed "received $got of $arg1 bytes"
		verify_checksum "$tmp" "$arg2"
		install_binary
		;;
	url)
		command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1 || fail no_downloader "neither curl nor wget is installed"
		emit PROGRESS "Downloading kaji $version ($os/$arch)"
		download "$arg1" "$tmp" || fail download_failed "$arg1"
		if [ -n "$arg2" ]; then
			sum=$(download_stdout "$arg2" | awk 'NR==1{print $1}') || fail download_failed "$arg2"
			[ -n "$sum" ] || fail download_failed "$arg2"
			verify_checksum "$tmp" "$sum"
		fi
		install_binary
		;;
	none)
		[ -x "$bin" ] || fail install_failed "$bin is missing"
		;;
	*) fail install_failed "unknown source $source" ;;
	esac

	# KAJI_NO_FORWARD keeps this very binary from handing the command to a newer build that the daemon updated itself to.
	reported=$(KAJI_NO_FORWARD=1 "$bin" version --json 2>/dev/null) || fail install_failed "$bin does not run on $os/$arch"
	case "$reported" in
	*"\"$version\""*) ;;
	*) fail install_failed "$bin reports $reported, want $version" ;;
	esac
	ln -sfn "$bin" "$link" || fail install_failed "cannot link $link"
	emit PROGRESS "Installed ~/.kaji/bin/kaji -> ~/.kaji/server/$version/kaji"

	# The host must not be left without a daemon when the connection drops between the stop and the start. Handlers that do nothing, unlike ignored signals, are not passed on to the daemon.
	trap : HUP PIPE TERM
	case "$restart" in
	1)
		emit PROGRESS "Stopping the previous daemon"
		out=$("$link" daemon stop --when-idle --keep-terminals 2>&1) || case "$out" in
		*"daemon is busy"*) fail sessions_block_update "$(summary "$out")" ;;
		*) fail stop_failed "$(summary "$out")" ;;
		esac
		;;
	force)
		emit PROGRESS "Stopping the previous daemon"
		"$link" daemon stop --keep-terminals >/dev/null 2>&1 || "$link" daemon stop >/dev/null 2>&1 || true
		;;
	esac
	if [ "$service" = "1" ]; then
		emit PROGRESS "Installing the user service"
	else
		emit PROGRESS "Starting the daemon on 127.0.0.1:$port"
	fi
	if ! out=$(start_daemon); then
		reason=$(summary "$out")
		old="$root/server/$rollback/kaji"
		if [ -n "$rollback" ] && [ -x "$old" ]; then
			emit PROGRESS "Starting kaji $rollback again"
			"$link" daemon stop --keep-terminals >/dev/null 2>&1 || true
			ln -sfn "$old" "$link"
			start_daemon >/dev/null || reason="$reason; kaji $rollback did not start again either"
		fi
		fail start_failed "$reason"
	fi
	emit READY "$version"
}

start_daemon() {
	if [ "$service" = "1" ]; then
		KAJI_NO_FORWARD=1 "$link" daemon service install --listen "127.0.0.1:$port" 2>&1
	else
		KAJI_NO_FORWARD=1 "$link" daemon start --listen "127.0.0.1:$port" 2>&1
	fi
}

summary() { echo "$1" | tail -n 3 | tr '\n' ' '; }

emit() { printf '%s %s\n' "$1" "$2"; }

fail() {
	rm -f "${tmp:-}"
	printf 'ERROR %s %s\n' "$1" "$2"
	exit 1
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	else
		openssl dgst -sha256 -r "$1" | awk '{print $1}'
	fi
}

verify_checksum() {
	want=$(printf '%s' "$2" | tr 'A-F' 'a-f')
	have=$(sha256 "$1")
	[ "$have" = "$want" ] || fail checksum_mismatch "got $have, want $want"
}

install_binary() {
	chmod 755 "$tmp" || fail install_failed "cannot chmod $tmp"
	mv -f "$tmp" "$bin" || fail install_failed "cannot move $tmp"
}

download() {
	if command -v curl >/dev/null 2>&1; then
		# With --retry, curl 8.14 of macOS ends with status 0 when the server refuses.
		curl -fsSL --retry 2 -o "$2" "$1" && [ -s "$2" ]
	else
		wget -q -O "$2" "$1"
	fi
}

download_stdout() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 2 "$1"
	else
		wget -q -O - "$1"
	fi
}

# Keep this the last line: bash reads it whole before main runs, so the streamed binary starts right after it.
main "$@"; exit $?
