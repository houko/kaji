//go:build !js && !windows

package providers

// refreshPath does something on Windows only: an installer there changes the PATH of the programs that start after it, while on other systems it is up to the user's shell.
func refreshPath() {}
