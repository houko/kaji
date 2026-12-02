//go:build !js && !ios && !android

package state

import (
	"os"
	"os/exec"
	"runtime"
)

// ExternalEditor describes a detected local IDE or file manager that can open a workspace.
type ExternalEditor struct {
	ID      string
	Label   string
	Command string
	AppName string // macOS .app bundle name
}

// DetectExternalEditors probes locally installed editors (excluding Trae/Kiro).
func DetectExternalEditors() []ExternalEditor {
	candidates := []ExternalEditor{
		{ID: "cursor", Label: "Cursor", Command: "cursor", AppName: "Cursor"},
		{ID: "vscode", Label: "VS Code", Command: "code", AppName: "Visual Studio Code"},
		{ID: "zed", Label: "Zed", Command: "zed", AppName: "Zed"},
		{ID: "goland", Label: "GoLand", Command: "goland", AppName: "GoLand"},
		{ID: "intellij", Label: "IntelliJ IDEA", Command: "idea", AppName: "IntelliJ IDEA"},
		{ID: "pycharm", Label: "PyCharm", Command: "pycharm", AppName: "PyCharm"},
		{ID: "webstorm", Label: "WebStorm", Command: "webstorm", AppName: "WebStorm"},
		{ID: "xcode", Label: "Xcode", Command: "xed", AppName: "Xcode"},
	}
	var out []ExternalEditor
	for _, c := range candidates {
		if _, err := exec.LookPath(c.Command); err == nil {
			out = append(out, c)
			continue
		}
		if runtime.GOOS == "darwin" && c.AppName != "" {
			if _, err := os.Stat("/Applications/" + c.AppName + ".app"); err == nil {
				out = append(out, c)
			}
		}
	}
	if runtime.GOOS == "darwin" {
		out = append(out, ExternalEditor{ID: "finder", Label: "Finder", AppName: "Finder"})
	}
	return out
}

// OpenInExternalEditor launches the chosen local editor on targetPath.
func OpenInExternalEditor(ed ExternalEditor, targetPath string) error {
	if runtime.GOOS == "darwin" {
		if ed.ID == "finder" {
			return exec.Command("open", targetPath).Start()
		}
		if ed.AppName != "" {
			if _, err := os.Stat("/Applications/" + ed.AppName + ".app"); err == nil {
				return exec.Command("open", "-a", ed.AppName, targetPath).Start()
			}
		}
	}
	if ed.Command != "" {
		return exec.Command(ed.Command, targetPath).Start()
	}
	return exec.Command("open", targetPath).Start()
}
