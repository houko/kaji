//go:build (!darwin || ios) && !js

package resources

import "context"

func listProcessesForOwners(ctx context.Context, owners []Owner) ([]procInfo, error) {
	if len(owners) == 0 {
		return nil, nil
	}
	return listProcesses(ctx)
}
