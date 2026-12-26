//go:build !js && !ios && !android

package state

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/sshtunnel"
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
		{ID: "windsurf", Label: "Windsurf", Command: "windsurf", AppName: "Windsurf"},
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

// ErrRemoteEditorUnsupported is returned for editors that cannot open a folder on an SSH host (Orca remote-editor-unsupported).
var ErrRemoteEditorUnsupported = errors.New("this editor cannot open folders on SSH hosts")

// SupportsRemoteSSH reports whether the editor opens SSH workspaces: the VS Code family through Remote-SSH and Zed through ssh:// URLs.
func (ed ExternalEditor) SupportsRemoteSSH() bool {
	switch ed.ID {
	case "vscode", "cursor", "windsurf", "zed":
		return true
	}
	return false
}

// RemoteEditorArgs builds the launch arguments that open remotePath on an SSH host (Orca remote-ssh-editor-launch.ts): `--remote ssh-remote+<authority> <path>` for the VS Code family (Cursor adds --new-window so it does not reuse the last workbench) and a `ssh://[user@]host[:port]/path` URL for Zed.
func RemoteEditorArgs(ed ExternalEditor, t sshtunnel.Target, remotePath string) ([]string, error) {
	if !ed.SupportsRemoteSSH() {
		return nil, ErrRemoteEditorUnsupported
	}
	t, err := t.Normalize()
	if err != nil {
		return nil, err
	}
	if !path.IsAbs(remotePath) {
		return nil, errors.New("the remote workspace path is not absolute")
	}
	if ed.ID == "zed" {
		user, host := "", t.Host
		if at := strings.LastIndex(host, "@"); at >= 0 {
			user, host = host[:at], host[at+1:]
		}
		if strings.Contains(host, ":") {
			host = "[" + strings.Trim(host, "[]") + "]"
		}
		u := url.URL{Scheme: "ssh", Host: host, Path: remotePath}
		if user != "" {
			u.User = url.User(user)
		}
		if t.SSHPort != 0 {
			u.Host += ":" + strconv.Itoa(t.SSHPort)
		}
		return []string{u.String()}, nil
	}
	// Remote-SSH authorities carry [user@]host only; a custom port needs a Host alias in ~/.ssh/config.
	if t.SSHPort != 0 && t.SSHPort != 22 {
		return nil, errors.New("add a Host alias with this Port to ~/.ssh/config to open the workspace in " + ed.Label)
	}
	args := []string{"--remote", "ssh-remote+" + t.Host, remotePath}
	if ed.ID == "cursor" {
		args = append([]string{"--new-window"}, args...)
	}
	return args, nil
}

// OpenRemoteInExternalEditor opens remotePath on an SSH host in the chosen editor.
func OpenRemoteInExternalEditor(ed ExternalEditor, t sshtunnel.Target, remotePath string) error {
	args, err := RemoteEditorArgs(ed, t, remotePath)
	if err != nil {
		return err
	}
	bin, ok := ed.binary()
	if !ok {
		bin = ed.Command
	}
	return exec.Command(bin, args...).Start()
}

// binary is the editor's shell command. Editors installed without it still ship it inside the app bundle.
func (ed ExternalEditor) binary() (string, bool) {
	if p, err := exec.LookPath(ed.Command); err == nil {
		return p, true
	}
	if runtime.GOOS == "darwin" && ed.AppName != "" {
		for _, rel := range []string{"Contents/Resources/app/bin/" + ed.Command, "Contents/MacOS/cli", "Contents/MacOS/" + ed.Command} {
			if p := filepath.Join("/Applications", ed.AppName+".app", rel); isExecutableFile(p) {
				return p, true
			}
		}
	}
	return "", false
}

// OpensFiles reports whether the editor opens single files, of an SSH host when remote. Finder only shows folders, and only the VS Code family is known to open a file through SSH at a line.
func (ed ExternalEditor) OpensFiles(remote bool) bool {
	return ed.ID != "finder" && (!remote || ed.vsCode())
}

func (ed ExternalEditor) vsCode() bool {
	return ed.ID == "vscode" || ed.ID == "cursor" || ed.ID == "windsurf"
}

// fileArgs are the arguments that open file in the editor at line and column, which count from 1 and are 0 when not known. The IntelliJ family gets the line only: its command counts columns another way.
func (ed ExternalEditor) fileArgs(file string, line, column int) []string {
	if line <= 0 {
		return []string{file}
	}
	at := file + ":" + strconv.Itoa(line)
	if column > 0 {
		at += ":" + strconv.Itoa(column)
	}
	switch {
	case ed.vsCode():
		return []string{"--goto", at}
	case ed.ID == "zed":
		return []string{at}
	}
	return []string{"--line", strconv.Itoa(line), file}
}

// OpenFileInExternalEditor opens file in the chosen local editor, at line and column where they are known.
func OpenFileInExternalEditor(ed ExternalEditor, file string, line, column int) error {
	bin, ok := ed.binary()
	if !ok {
		// Without its command the editor can only be handed the file.
		return OpenInExternalEditor(ed, file)
	}
	return exec.Command(bin, ed.fileArgs(file, line, column)...).Start()
}

// remoteFileArgs are the arguments that open file of an SSH host in the editor at line and column.
func (ed ExternalEditor) remoteFileArgs(t sshtunnel.Target, file string, line, column int) ([]string, error) {
	if !ed.OpensFiles(true) {
		return nil, ErrRemoteEditorUnsupported
	}
	args, err := RemoteEditorArgs(ed, t, file)
	if err != nil {
		return nil, err
	}
	// The path is the last argument.
	return append(args[:len(args)-1], ed.fileArgs(file, line, column)...), nil
}

// OpenRemoteFileInExternalEditor opens file of an SSH host in the chosen editor, at line and column where they are known.
func OpenRemoteFileInExternalEditor(ed ExternalEditor, t sshtunnel.Target, file string, line, column int) error {
	args, err := ed.remoteFileArgs(t, file, line, column)
	if err != nil {
		return err
	}
	bin, ok := ed.binary()
	if !ok {
		bin = ed.Command
	}
	return exec.Command(bin, args...).Start()
}

func isExecutableFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}
