package relay

import (
	"net"
	"syscall"
	"testing"
)

func TestLocalConnectionsKeepTheirReadBuffer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	size := func() (n int) {
		raw, err := conn.(*net.TCPConn).SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		if ctlErr := raw.Control(func(fd uintptr) { n, err = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF) }); ctlErr != nil || err != nil {
			t.Fatal(ctlErr, err)
		}
		return n
	}
	before := size()
	KeepReadBuffer(conn)
	if after := size(); after <= before {
		t.Fatalf("the buffer has %d bytes, and had %d before", after, before)
	}
}
