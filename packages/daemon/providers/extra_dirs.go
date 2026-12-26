//go:build !js

package providers

import "encoding/json"

// addDirArgs names further folders to an agent whose command line takes them one --add-dir at a time.
func addDirArgs(dirs []string) []string {
	var args []string
	for _, dir := range dirs {
		args = append(args, "--add-dir", dir)
	}
	return args
}

// acpTakesDirectories reports whether an agent said in its answer to initialize that a session may span further folders.
func acpTakesDirectories(initResult json.RawMessage) bool {
	var init struct {
		AgentCapabilities struct {
			SessionCapabilities struct {
				AdditionalDirectories json.RawMessage `json:"additionalDirectories"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initResult, &init)
	v := string(init.AgentCapabilities.SessionCapabilities.AdditionalDirectories)
	return v != "" && v != "null" && v != "false"
}
