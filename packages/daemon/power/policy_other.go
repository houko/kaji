//go:build (!darwin && !linux && !windows && !js) || ios

package power

func readConstrained() bool { return false }
