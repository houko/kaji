# Reports every kaji on a host together with the Kaji home it belongs to, streamed over `ssh <host> sh -s`. It changes nothing.
# Each kaji gives a block that ends with __KAJI_PROBE_END__ and that ParseProbeOutput reads. The first block has only the platform.
# Everything runs inside main, so that no command takes the rest of this script for its input.
main() {
	# The daemon of this host is meant, whichever one the user's shell points kaji at.
	unset KAJI_HOST
	default_home="${KAJI_HOME:-$HOME/.kaji}"
	seen=
	echo __KAJI_PROBE_UNAME__
	uname -sm
	echo __KAJI_PROBE_END__

	report "$HOME/.kaji/bin/kaji" "$default_home"

	# The service that `kaji daemon service install` or a desktop session set up, wherever its kaji and its home are.
	program='' home='' last=''
	while IFS= read -r arg; do
		[ -n "$program" ] || program=$arg
		case "$last $arg" in
		"--home "*) home=$arg ;;
		*" --home="*) home=${arg#--home=} ;;
		esac
		last=$arg
	done <<ARGS
$(service_arguments)
ARGS
	report "$program" "${home:-$default_home}"

	# A login shell knows folders that the shell of a remote command does not.
	shell_bin='' shell_home=''
	while IFS= read -r line; do
		case "$line" in
		/*/kaji) shell_bin=$line ;;
		KAJI_HOME=/*) shell_home=${line#KAJI_HOME=} ;;
		esac
	done <<SHELL
$("${SHELL:-/bin/sh}" -lc 'command -v kaji; echo "KAJI_HOME=$KAJI_HOME"' 2>/dev/null </dev/null)
SHELL
	report "$shell_bin" "${shell_home:-$default_home}"
	report "$(command -v kaji)" "$default_home"
	report "$HOME/.local/bin/kaji" "$default_home"
}

# service_arguments prints the command of the daemon's service, one argument per line.
service_arguments() {
	if [ "$(uname -s)" = Darwin ]; then
		plist="$HOME/Library/LaunchAgents/dev.yldm.kaji.daemon.plist"
		[ -f "$plist" ] || return 0
		i=0
		while arg=$(PATH="$PATH:/usr/libexec" PlistBuddy -c "Print :ProgramArguments:$i" "$plist" 2>/dev/null </dev/null); do
			printf '%s\n' "$arg"
			i=$((i + 1))
		done
		return 0
	fi
	pid=$(XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}" systemctl --user show kaji.service -p MainPID 2>/dev/null </dev/null)
	pid=${pid#MainPID=}
	[ "${pid:-0}" -gt 0 ] 2>/dev/null && tr '\0' '\n' <"/proc/$pid/cmdline" 2>/dev/null
}

# report asks the kaji $1 for its version and for the daemon of the home $2, unless it did so before.
report() {
	{ [ -n "$1" ] && [ -x "$1" ]; } || return 0
	case "$seen" in *"|$1 $2|"*) return 0 ;; esac
	seen="$seen|$1 $2|"
	echo __KAJI_PROBE_HOME__
	printf '%s\n' "$2"
	echo __KAJI_PROBE_UNAME__
	uname -sm
	echo __KAJI_PROBE_VERSION__
	KAJI_HOME="$2" KAJI_NO_FORWARD=1 "$1" version --json 2>/dev/null </dev/null
	echo
	echo __KAJI_PROBE_STATUS__
	KAJI_HOME="$2" "$1" daemon status --json 2>/dev/null </dev/null
	echo
	echo __KAJI_PROBE_END__
}

main
