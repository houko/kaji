//go:build !js && !ios && !android

package devrelease

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DaemonTarget identifies a verified kaji-cli backend binary selected for a home directory.
type DaemonTarget struct {
	ID       string `json:"id,omitempty"`
	Binary   string `json:"binary,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Revision string `json:"revision,omitempty"`
	Version  string `json:"version,omitempty"`
	Repo     string `json:"repo,omitempty"`
	// Protocol and MinProtocol are the newest and the oldest wire protocol version the backend speaks; zero when unknown.
	Protocol    int `json:"protocol,omitempty"`
	MinProtocol int `json:"minProtocol,omitempty"`
}

// DaemonSelection persists the active and previous backend selections in <home>/daemon-builds/selected.json.
type DaemonSelection struct {
	Current  DaemonTarget `json:"current"`
	Previous DaemonTarget `json:"previous"`
}

// DaemonStore returns the backend-only release store under <home>/daemon-builds.
func DaemonStore(home string) (Store, error) {
	dir, err := config.ResolveHomeDir(home)
	if err != nil {
		return Store{}, err
	}
	return Store{Root: filepath.Join(dir, "daemon-builds")}, nil
}

// DaemonSelectionPath returns <home>/daemon-builds/selected.json.
func DaemonSelectionPath(home string) (string, error) {
	st, err := DaemonStore(home)
	if err != nil {
		return "", err
	}
	return filepath.Join(st.Root, "selected.json"), nil
}

// LoadDaemonSelection reads <home>/daemon-builds/selected.json; missing file yields the zero value.
func LoadDaemonSelection(home string) (DaemonSelection, error) {
	path, err := DaemonSelectionPath(home)
	if err != nil {
		return DaemonSelection{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return DaemonSelection{}, nil
	}
	if err != nil {
		return DaemonSelection{}, err
	}
	var sel DaemonSelection
	if err := json.Unmarshal(data, &sel); err != nil {
		return DaemonSelection{}, err
	}
	return sel, nil
}

// SaveDaemonSelection atomically persists sel to <home>/daemon-builds/selected.json.
func SaveDaemonSelection(home string, sel DaemonSelection) error {
	path, err := DaemonSelectionPath(home)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return WriteJSON(path, sel)
}

// SelectDaemon advances <home>/daemon-builds/selected.json so Previous holds the prior Current and Current holds target.
func SelectDaemon(home string, target DaemonTarget) (DaemonSelection, error) {
	st, err := DaemonStore(home)
	if err != nil {
		return DaemonSelection{}, err
	}
	if err := os.MkdirAll(st.Root, 0700); err != nil {
		return DaemonSelection{}, err
	}
	lock, err := st.PublicationLock()
	if err != nil {
		return DaemonSelection{}, err
	}
	defer lock.Release()
	sel, err := LoadDaemonSelection(home)
	if err != nil {
		return DaemonSelection{}, err
	}
	if sel.Current != target {
		sel.Previous = sel.Current
		sel.Current = target
	}
	if err := SaveDaemonSelection(home, sel); err != nil {
		return DaemonSelection{}, err
	}
	return sel, nil
}

// VerifyDaemonTarget verifies a DaemonTarget and returns its executable binary path and version.
func VerifyDaemonTarget(home string, t DaemonTarget) (binary, version string, err error) {
	if t.ID != "" {
		st, err := DaemonStore(home)
		if err != nil {
			return "", "", err
		}
		m, err := st.VerifyDaemon(t.ID)
		if err != nil {
			return "", "", err
		}
		if t.Revision != "" && m.Revision != t.Revision {
			return "", "", errors.New("unexpected backend revision")
		}
		bin := Binary(st.Release(t.ID), "kaji-cli")
		if !isExecutableFile(bin) {
			return "", "", fmt.Errorf("backend binary %s is not executable", bin)
		}
		ver := t.Version
		if ver == "" {
			ver = Version(m)
		}
		return bin, ver, nil
	}
	if t.Binary == "" {
		return "", "", errors.New("empty daemon target")
	}
	if t.Protocol != 0 {
		if _, err := protocol.NegotiateProtocol(protocol.SupportedProtocols(), protocol.AnnouncedProtocols(t.MinProtocol, t.Protocol)); err != nil {
			return "", "", err
		}
	}
	if !isExecutableFile(t.Binary) {
		return "", "", fmt.Errorf("backend binary %s is not executable", t.Binary)
	}
	if t.SHA256 != "" {
		actual, err := Digest(t.Binary)
		if err != nil {
			return "", "", err
		}
		if actual != t.SHA256 {
			return "", "", fmt.Errorf("checksum mismatch for %s", t.Binary)
		}
	}
	return t.Binary, t.Version, nil
}

// SelectedDaemon resolves and verifies the active backend selection for home, returning its version, executable path, and true if valid.
func SelectedDaemon(home string) (version, binary string, ok bool) {
	sel, err := LoadDaemonSelection(home)
	if err != nil || (sel.Current.ID == "" && sel.Current.Binary == "") {
		return "", "", false
	}
	bin, ver, err := VerifyDaemonTarget(home, sel.Current)
	if err != nil {
		return "", "", false
	}
	return ver, bin, true
}

// ActiveDaemonBinary returns the verified selected backend binary for home, or empty when none is selected or valid.
func ActiveDaemonBinary(home string) string {
	_, bin, ok := SelectedDaemon(home)
	if !ok {
		return ""
	}
	return bin
}

func isExecutableFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular() && (info.Mode()&0o111 != 0 || strings.HasSuffix(strings.ToLower(p), ".exe"))
}
