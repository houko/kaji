//go:build !js

package daemoncmd

import (
	"log/slog"
	"os"

	"github.com/yldm-ai/kaji/packages/daemon/toolpath"
)

// sessionEnv names the variables that say which session or terminal session a process belongs to.
var sessionEnv = []string{
	// Kaji's own sessions and terminals.
	"KAJI_SESSION_ID", "KAJI_SESSION_CWD", "KAJI_WORKSPACE_ID",
	"KAJI_TERMINAL_ID", "KAJI_ACTIVITY_TOKEN", "KAJI_TERMINAL_ACTIVITY_URL", "KAJI_HOOK_CLI",
	// Claude Code sets these for the commands it runs.
	"CLAUDECODE", "CLAUDE_PID", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN", "AI_AGENT",
	// Codex.
	"CODEX_THREAD_ID", "CODEX_SESSION_ID",
}

// prepareDaemonEnv makes the environment this process was started with one for a daemon, which passes it on to everything it starts.
func prepareDaemonEnv() {
	leaveCallerSession()
	if err := toolpath.Augment(); err != nil {
		slog.Warn("complete the PATH of the daemon", "err", err)
	}
}

// leaveCallerSession drops the variables of the session or terminal session the daemon was started from. The daemon outlives that session and passes its environment on to every terminal, script and session it starts, which would then take themselves for that session. Everything else, such as API keys, proxies and SSH_AUTH_SOCK, stays.
func leaveCallerSession() {
	for _, name := range sessionEnv {
		_ = os.Unsetenv(name)
	}
}
