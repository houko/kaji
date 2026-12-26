//go:build !js && !ios && !android

package cluster

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// Find returns a client of the balancer with process ID pid that runs for home.
func Find(ctx context.Context, home string, pid int) (*Client, error) {
	name := strconv.Itoa(pid) + "-balancer.ctl"
	trySocket := func(socket string) (*Client, bool) {
		if _, err := os.Lstat(socket); err != nil {
			return nil, false
		}
		c := NewClient(socket)
		if st, err := c.Status(ctx); err == nil && st.BalancerPID == pid {
			return c, true
		}
		return nil, false
	}
	if c, ok := trySocket(filepath.Join(home, "cluster", name)); ok {
		return c, nil
	}
	// SocketDir uses /tmp when the path in home is too long.
	elsewhere, _ := filepath.Glob(filepath.Join("/tmp", "kaji-cluster-*", name))
	for _, socket := range elsewhere {
		if c, ok := trySocket(socket); ok {
			return c, nil
		}
	}
	return nil, fmt.Errorf("the load balancer (pid %d) does not answer", pid)
}
