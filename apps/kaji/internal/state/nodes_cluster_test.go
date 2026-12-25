package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A question the user has not answered goes away with what it is about.
func TestClusterActionApplies(t *testing.T) {
	st := protocol.ClusterStatus{BalancerPID: 1, Members: []protocol.ClusterMember{{PID: 2}}, Previous: "0.1.1.4"}
	for _, tc := range []struct {
		name string
		st   protocol.ClusterStatus
		req  protocol.ClusterActionRequest
		want bool
	}{
		{"drain a daemon that is there", st, protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: 2}, true},
		{"drain a daemon that left", st, protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: 3}, false},
		{"roll back", st, protocol.ClusterActionRequest{Action: protocol.ClusterRollBack}, true},
		{"roll back to nothing", protocol.ClusterStatus{BalancerPID: 1}, protocol.ClusterActionRequest{Action: protocol.ClusterRollBack}, false},
		{"update", st, protocol.ClusterActionRequest{Action: protocol.ClusterUpdate}, true},
		{"update without a load balancer", protocol.ClusterStatus{}, protocol.ClusterActionRequest{Action: protocol.ClusterUpdate}, false},
	} {
		if got := clusterActionApplies(tc.st, tc.req); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
