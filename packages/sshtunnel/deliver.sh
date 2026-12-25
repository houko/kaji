# Installs a kaji build beside the others of a host's Kaji home and runs it, streamed over `ssh <host> bash -s -- <args>`. The running daemon is left to that build.
# Arguments: <name> <size> <sha256> <source> <kaji arguments...>
#   source "stdin":     the binary follows this script on stdin.
#   source "installed": it was delivered before; prints MISSING when it is not there or differs.
# Prints "ERROR <code> <detail>" when it cannot install the build, and otherwise what the build prints.
# Everything runs inside main, which bash parses in full before it reads the streamed binary.
set -u
umask 077

main() {
	name=$1 size=$2 want=$3 source=$4
	shift 4
	# The daemon of this host is meant, whichever one the user's shell points kaji at.
	unset KAJI_HOST
	home="${KAJI_HOME:-$HOME/.kaji}"
	builds="$home/daemon-builds"
	dir="$builds/versions/$name"
	bin="$dir/kaji-cli"

	if [ "$source" = "stdin" ]; then
		mkdir -p "$dir" || fail install_failed "cannot create $dir"
		tmp="$builds/.receiving.$$"
		trap 'rm -f "$tmp"' EXIT
		head -c "$size" >"$tmp" || fail install_failed "cannot write $tmp"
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
