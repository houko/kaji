//go:build ios

package resources

import "context"

// listProcesses reports no processes on iOS: the app sandbox refuses to list other processes (sysctl kern.proc answers EPERM), and an iOS app cannot start child processes, so no owner has a process tree to attribute.
func listProcesses(context.Context) ([]procInfo, error) { return nil, nil }
