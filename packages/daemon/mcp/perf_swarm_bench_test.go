//go:build !js

package mcp

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPlaceWithRoom(b *testing.B) {
	cpu := 35.0
	load := 2.4
	memHigh := uint64(16 << 30)
	memLow := uint64(512 << 20)
	makeHosts := func() []*swarmHost {
		hosts := make([]*swarmHost, 8)
		for i := range hosts {
			mem := memHigh
			if i == 1 || i == 5 {
				mem = memLow
			}
			hosts[i] = &swarmHost{
				id:   fmt.Sprintf("host-%d", i),
				name: fmt.Sprintf("node-%d", i),
				status: protocol.MachineStatus{
					Cores:           12,
					RunningSessions: i % 4,
					CPUBusyPercent:  &cpu,
					Load1:           &load,
					MemoryAvailable: &mem,
					Disks:           []protocol.DiskStatus{{Path: "/", Free: 100 << 30}},
				},
			}
		}
		return hosts
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		hosts := makeHosts()
		for range 32 {
			_ = placeWithRoom(hosts, 0.85)
		}
	}
}
