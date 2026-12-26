//go:build !js && !ios && !android

package service

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// jobEnded matches what `launchctl print` says of a job whose process ended by itself or by a signal.
var jobEnded = regexp.MustCompile(`last (?:exit code = (\d+)|terminating signal = )`)

// StartInDesktopSession runs argv, a command that starts something in the background and ends, once in the user's desktop session, and reports whether it succeeded. It does nothing and is false when this process is in that session already, when nobody is logged in at the computer, and on systems without launchd.
//
// macOS gives a process started over SSH a session of its own, in which the login keychain stays locked and nothing can ask the user, so agents that keep their login there find none. The job is taken away as soon as it ended and is not installed for later logins; what it started keeps running.
func StartInDesktopSession(argv []string, timeout time.Duration) bool {
	if session, err := run("launchctl", "managername"); err != nil || session != "Background" {
		return false
	}
	dir, err := os.MkdirTemp("", "kaji-start-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	label := Label + "." + filepath.Base(dir)
	plist := filepath.Join(dir, "job.plist")
	cwd, _ := os.Getwd()
	// The environment can hold secrets, so only the user can read the file, and it goes as soon as launchd has read it.
	if err := os.WriteFile(plist, []byte(renderJob(label, cwd, argv, desktopEnv(os.Environ()))), 0o600); err != nil {
		return false
	}
	job := launchdDomain() + "/" + label
	_, err = run("launchctl", "bootstrap", launchdDomain(), plist)
	_ = os.Remove(plist)
	if err != nil {
		return false
	}
	defer func() { _, _ = run("launchctl", "bootout", job) }()
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		out, err := run("launchctl", "print", job)
		if err != nil {
			return false
		}
		if m := jobEnded.FindStringSubmatch(out); m != nil {
			return m[1] == "0"
		}
	}
	return false
}

// desktopEnv is environ without what belongs to the SSH connection or to the launchd session it came from. The desktop session has its own SSH agent, which outlives the connection.
func desktopEnv(environ []string) []string {
	if len(environ) == 0 {
		return nil
	}
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		if name, _, ok := strings.Cut(kv, "="); ok && name != "" && !strings.HasPrefix(name, "SSH_") && !strings.HasPrefix(name, "XPC_") {
			out = append(out, kv)
		}
	}
	return out
}

const jobPlistHeader = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
<key>Label</key>
<string>`

// renderJob renders a launchd job that runs argv once and leaves the processes it started alone when it ends.
func renderJob(label, cwd string, argv, env []string) string {
	size := len(jobPlistHeader) + len(label) + len(cwd) + 256
	for _, a := range argv {
		size += len(a) + 20
	}
	for _, kv := range env {
		size += len(kv) + 32
	}
	var b strings.Builder
	b.Grow(size)
	b.WriteString(jobPlistHeader)
	writeXMLText(&b, label)
	b.WriteString("</string>\n<key>RunAtLoad</key>\n<true/>\n<key>AbandonProcessGroup</key>\n<true/>\n")
	if cwd != "" {
		b.WriteString("<key>WorkingDirectory</key>\n<string>")
		writeXMLText(&b, cwd)
		b.WriteString("</string>\n")
	}
	b.WriteString("<key>ProgramArguments</key>\n<array>\n")
	for _, a := range argv {
		b.WriteString("<string>")
		writeXMLText(&b, a)
		b.WriteString("</string>\n")
	}
	b.WriteString("</array>\n<key>EnvironmentVariables</key>\n<dict>\n")
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		b.WriteString("<key>")
		writeXMLText(&b, name)
		b.WriteString("</key>\n<string>")
		writeXMLText(&b, value)
		b.WriteString("</string>\n")
	}
	b.WriteString("</dict>\n</dict>\n</plist>\n")
	return b.String()
}
