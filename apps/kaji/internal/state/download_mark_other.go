//go:build !darwin && !windows

package state

// markDownloaded does nothing where the system has no mark for a downloaded file.
func markDownloaded(string) {}
