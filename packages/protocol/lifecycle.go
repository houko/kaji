package protocol

import "time"

// Daemon lifecycle RPCs (Paseo restart_server_request, shutdown_server_request, diagnostics.request) plus a daemon log tail, which let a client manage a remote or headless daemon.
const (
	MsgRestartServerReq   = "restart_server_request"
	MsgRestartServerResp  = "restart_server_response"
	MsgShutdownServerReq  = "shutdown_server_request"
	MsgShutdownServerResp = "shutdown_server_response"
	MsgDiagnosticsReq     = "diagnostics.request"
	MsgDiagnosticsResp    = "diagnostics.response"
	MsgDaemonLogsReq      = "daemon.logs.request"
	MsgDaemonLogsResp     = "daemon.logs.response"
)

// RestartServerRequest asks the daemon to restart its process. Terminals survive unless KillTerminals is set.
type RestartServerRequest struct {
	Reason        string `json:"reason,omitempty"`
	KillTerminals bool   `json:"killTerminals,omitempty"`
}

// ShutdownServerRequest asks the daemon to exit. Terminals are closed unless KeepTerminals is set.
type ShutdownServerRequest struct {
	KeepTerminals bool `json:"keepTerminals,omitempty"`
}

// LifecycleAck acknowledges a restart or shutdown request before the daemon acts on it.
type LifecycleAck struct {
	Status    string    `json:"status"` // "restart_requested" | "shutdown_requested"
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"startedAt"`
	Reason    string    `json:"reason,omitempty"`
}

// DiagnosticsResponse carries a redacted, human-readable daemon diagnostic report.
type DiagnosticsResponse struct {
	Diagnostic string `json:"diagnostic"`
}

// DaemonLogsRequest asks for the last Lines lines of the daemon log (default 100, max 2000).
type DaemonLogsRequest struct {
	Lines int `json:"lines,omitempty"`
}

// DaemonLogsResponse returns the tail of $KAJI_HOME/daemon.log.
type DaemonLogsResponse struct {
	Path  string   `json:"path"`
	Lines []string `json:"lines"`
}
