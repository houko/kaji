//go:build !js

package relay

import (
	"net"
	"runtime"
)

// localReadBytes is more than a program that reads all the time leaves in the system on a connection within the computer.
const localReadBytes = 512 << 10

// KeepReadBuffer fixes the receive buffer of a connection within this computer. Linux sizes it by itself and, when a burst does not fit, can shrink it to a few kilobytes: such a connection then carries one small window every 200 ms for the rest of its life. Seen with Linux 6.17. Connections to other computers keep the automatic size, which a long way needs.
func KeepReadBuffer(conn net.Conn) {
	if runtime.GOOS != "linux" {
		return
	}
	c, ok := conn.(interface{ SetReadBuffer(bytes int) error })
	if !ok {
		return
	}
	if addr, ok := conn.RemoteAddr().(*net.TCPAddr); ok && addr.IP.IsLoopback() {
		_ = c.SetReadBuffer(localReadBytes)
	}
}
