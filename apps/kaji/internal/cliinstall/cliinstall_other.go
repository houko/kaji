//go:build js || ios || android

package cliinstall

// Status describes the kaji command on PATH; mobile and web builds have none.
type Status struct {
	Available    bool   `json:"available"`
	Installed    bool   `json:"installed"`
	Owned        bool   `json:"owned"`
	Target       string `json:"target"`
	Source       string `json:"source,omitempty"`
	ShellUpdated bool   `json:"shellUpdated,omitempty"`
	RCFile       string `json:"rcFile,omitempty"`
}

// Env is empty on platforms without a command line.
type Env struct{}

func CurrentEnv(string) Env         { return Env{} }
func GetStatus(Env) Status          { return Status{} }
func Install(Env) (Status, error)   { return Status{}, nil }
func Uninstall(Env) (Status, error) { return Status{}, nil }
