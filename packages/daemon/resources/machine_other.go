//go:build (!darwin && !linux && !windows) || ios

package resources

import "context"

func readPowerConcurrent() bool                     { return false }
func readOnBattery(context.Context) (bool, bool)    { return false, false }
func readIdleSeconds(context.Context) (int64, bool) { return 0, false }
