//go:build unix && !js

package resources

import "context"

// listProcesses lists every process with ps, which macOS, Linux and the BSDs all ship.
func listProcesses(ctx context.Context) ([]procInfo, error) {
	out, err := runTool(ctx, "ps", psArgs...)
	if err != nil {
		return nil, err
	}
	return parsePS(out), nil
}
