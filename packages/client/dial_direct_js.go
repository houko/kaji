//go:build js

package client

import "github.com/coder/websocket"

func directDialOptions() *websocket.DialOptions { return nil }
