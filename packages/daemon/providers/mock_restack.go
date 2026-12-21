//go:build !js

package providers

import (
	"context"
	"os/exec"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoRestackRe finds the merge base the built-in restack prompt names ("Rewrite the commits on `branch` since `sha`").
var demoRestackRe = regexp.MustCompile("Rewrite the commits on `[^`]+` since `([0-9a-f]{7,64})`")

// demoRestackBase returns the merge base of a restack prompt.
func demoRestackBase(prompt string) (string, bool) {
	m := demoRestackRe.FindStringSubmatch(prompt)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// runDemoRestack restacks the branch as a real agent would, so Restack can be explored offline: it folds the commits since base into one commit named after the oldest of them, which keeps the final tree unless a commit hook changes it.
func (m *MockProvider) runDemoRestack(ctx context.Context, req TurnRequest, sink EventSink, base string) error {
	subjects, err := demoGit(ctx, req.Cwd, "log", "--reverse", "--format=%s", base+"..HEAD")
	if err != nil {
		return nil
	}
	message := strings.TrimSpace(strings.SplitN(subjects, "\n", 2)[0])
	if message == "" {
		return nil
	}
	short := base
	if len(short) > 12 {
		short = short[:12]
	}
	command := "git reset --soft " + short + " && git commit -m " + `"` + message + `"`
	callID := "call-" + uuid.NewString()[:8]
	sink.OnToolCallStart(callID, "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command, Cwd: req.Cwd})
	output, err := demoGit(ctx, req.Cwd, "reset", "--soft", base)
	if err == nil {
		var out string
		out, err = demoGit(ctx, req.Cwd, "commit", "--quiet", "-m", message)
		output += out
	}
	code := 0
	status := protocol.ToolCallCompleted
	if err != nil {
		code, status, output = 1, protocol.ToolCallFailed, output+err.Error()
	}
	sink.OnToolCallUpdate(callID, status, &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command, Cwd: req.Cwd, ExitCode: &code, Output: strings.TrimSpace(output)})
	return ctx.Err()
}

func demoGit(ctx context.Context, cwd string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	out, err := cmd.CombinedOutput()
	return string(out), err
}
