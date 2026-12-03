//go:build !darwin && !linux && !windows

package resources

import "context"

func readCPUBusy(context.Context) (float64, bool)                   { return 0, false }
func readLoad1() (float64, bool)                                    { return 0, false }
func readMemory(context.Context) (total, available uint64, ok bool) { return 0, 0, false }
func readOnBattery(context.Context) (bool, bool)                    { return false, false }
func readIdleSeconds(context.Context) (int64, bool)                 { return 0, false }
