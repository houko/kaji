//go:build !unix && !js

package terminal

import (
	"context"
	"strings"

	"github.com/shirou/gopsutil/v4/process"
)

// findForegroundChild returns the first child that is a program the shell started. Windows does not tell which one has the terminal, and gives the shell a console host of its own.
func findForegroundChild(ctx context.Context, _ *process.Process, children []*process.Process) *process.Process {
	for _, child := range children {
		name := strings.ToLower(programName(ctx, child))
		if name != "" && name != "conhost" && name != "openconsole" {
			return child
		}
	}
	return nil
}
