package tailnet

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The browser cannot host a native network stack.
const Supported = false

var errNative = errors.New("Tailscale requires the native Kaji app")

type Node struct{}

func New(string, string, http.Handler) *Node { return &Node{} }
func (*Node) Resume() error                  { return nil }
func (*Node) Close()                         {}
func (*Node) Manage(context.Context, protocol.TailnetRequest) (protocol.TailnetStatus, error) {
	return protocol.TailnetStatus{}, errNative
}
func (*Node) Dial(context.Context, string, string) (net.Conn, error) { return nil, errNative }

func ValidEndpoint(string) bool { return false }
