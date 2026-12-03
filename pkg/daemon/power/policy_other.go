//go:build !darwin && !linux && !windows && !js

package power

func readConstrained() bool { return false }
