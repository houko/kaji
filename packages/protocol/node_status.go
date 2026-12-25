package protocol

import "time"

// DaemonStatus is the part of daemon.status a client shows for each daemon it knows: its version, uptime and what it runs. The response carries further fields for the CLI and the daemon settings.
type DaemonStatus struct {
	ServerID        string    `json:"serverId"`
	Version         string    `json:"version"`
	UptimeSec       int64     `json:"uptimeSec"`
	StartedAt       time.Time `json:"startedAt"`
	Sessions        int       `json:"sessions"`
	RunningSessions int       `json:"runningSessions"`
	Terminals       int       `json:"terminals"`
	// Workers is how many agent worker processes are attached; nil from a daemon that predates the field or runs sessions in its own process.
	Workers *int `json:"workers,omitempty"`
	// Draining is set while the daemon holds new work to settle before a restart.
	Draining bool `json:"draining,omitempty"`
}
