# Installs a kaji build beside the others of a host's Kaji home and runs it, streamed over `ssh <host> bash -s -- <args>`. The running daemon is left to that build.
# Arguments: <name> <size> <sha256> <source> <home> <kaji arguments...>
#   source "stdin":     the binary follows this script on stdin.
#   source "url":       a line with the address to download the binary from follows this script on stdin. It is a line and not an argument because it may be signed, and other users of the host can see arguments.
#   source "installed": it was delivered before; prints MISSING when it is not there or differs.
#   home:               the Kaji home to install to and to run the build for; empty for the default one.
# Prints "ERROR <code> <detail>" when it cannot install the build, and otherwise what the build prints.
# Everything runs inside main, which bash parses in full before it reads the streamed binary.
set -u
umask 077

main() {
	name=$1 size=$2 want=$3 source=$4 home=$5
	shift 5
	# The daemon of this host is meant, whichever one the user's shell points kaji at.
	unset KAJI_HOST
	home="${home:-${KAJI_HOME:-$HOME/.kaji}}"
	builds="$home/daemon-builds"
	dir="$builds/versions/$name"
	bin="$dir/kaji-cli"

	if [ "$source" != "installed" ]; then
		mkdir -p "$dir" || fail install_failed "cannot create $dir"
		tmp="$builds/.receiving.$$"
		trap 'rm -f "$tmp"' EXIT
		if [ "$source" = "url" ]; then
			IFS= read -r url || fail download_failed "no address"
			download
		else
			head -c "$size" >"$tmp" || fail install_failed "cannot write $tmp"
		fi
		have=$(sha256 "$tmp")
		[ "$have" = "$want" ] || fail checksum_mismatch "got $have, want $want"
		chmod 700 "$tmp" && mv -f "$tmp" "$bin" || fail install_failed "cannot move $tmp"
	elif [ ! -x "$bin" ] || [ "$(sha256 "$bin")" != "$want" ]; then
		echo MISSING
		return 0
	fi
	# Cleanup leaves recent builds alone.
	touch "$bin" "$dir"
	# A lost connection must not end the build while the load balancer changes daemons.
	trap : HUP PIPE TERM
	"$bin" --home "$home" "$@" </dev/null
}

# download fetches $url to $tmp. Its messages leave the address out.
download() {
	if command -v curl >/dev/null 2>&1; then
		# With --retry, curl 8.14 of macOS ends with status 0 when the server refuses.
		err=$(printf 'url = "%s"\n' "$url" | curl -fsSL --globoff --retry 2 --connect-timeout 15 --speed-limit 1000 --speed-time 30 --max-filesize "$size" -o "$tmp" --config - 2>&1) && [ -s "$tmp" ] || fail download_failed "$(printf '%s' "$err" | tr '\n' ' ')"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -T 30 -O "$tmp" "$url" 2>/dev/null || fail download_failed "wget ended with status $?"
	else
		fail no_downloader "neither curl nor wget is installed"
	fi
}

fail() {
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

# Keep this the last line: bash reads it whole before main runs, so the streamed binary starts right after it.
main "$@"; exit $?
