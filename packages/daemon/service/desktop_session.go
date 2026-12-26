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
	var out []string
	for _, kv := range environ {
		if name, _, ok := strings.Cut(kv, "="); ok && name != "" && !strings.HasPrefix(name, "SSH_") && !strings.HasPrefix(name, "XPC_") {
			out = append(out, kv)
		}
	}
	return out
}

// renderJob renders a launchd job that runs argv once and leaves the processes it started alone when it ends.
func renderJob(label, cwd string, argv, env []string) string {
	var b strings.Builder
	text := func(tag, s string) {
		b.WriteString("<" + tag + ">")
		writeXMLText(&b, s)
		b.WriteString("</" + tag + ">\n")
	}
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
`)
	text("key", "Label")
	text("string", label)
	text("key", "RunAtLoad")
	b.WriteString("<true/>\n")
	text("key", "AbandonProcessGroup")
	b.WriteString("<true/>\n")
	if cwd != "" {
		text("key", "WorkingDirectory")
		text("string", cwd)
	}
	text("key", "ProgramArguments")
	b.WriteString("<array>\n")
	for _, a := range argv {
		text("string", a)
	}
	b.WriteString("</array>\n")
	text("key", "EnvironmentVariables")
	b.WriteString("<dict>\n")
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		text("key", name)
		text("string", value)
	}
	b.WriteString("</dict>\n</dict>\n</plist>\n")
	return b.String()
}
