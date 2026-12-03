//go:build !js

package power

func readConstrained() bool { return sysfsConstrained("/") }
