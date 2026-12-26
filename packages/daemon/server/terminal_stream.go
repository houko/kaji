//go:build !js

package server

import (
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/terminal"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// maxTerminalFrame bounds one frame of terminal output. What piles up behind a slow connection goes out in frames this large.
	maxTerminalFrame = 64 << 10
	// terminalSendBytes is how much terminal output may wait on a connection before its terminals hold back, so that chat and Git do not wait long behind them.
	terminalSendBytes = 256 << 10
	// terminalRoomBytes is how much of anything may wait before the terminals hold back. A file transfer keeps half of protocol.MaxOutboundBufferBytes waiting for as long as it runs, and a terminal goes on beside it.
	terminalRoomBytes = protocol.MaxOutboundBufferBytes * 3 / 4
	// terminalReset (RIS) brings a client's terminal back to a fresh one, which a snapshot starts from.
	terminalReset = "\x1bc"
)

// terminalStream sends the output of one terminal to one client as fast as the connection takes it. A client that falls behind by more than protocol.TerminalSoftBackpressureBytes loses the output in between and gets the terminal's screen again.
//
// Note: why output is dropped and not the connection, see .agents/notes/implemented/bug-fix/2026-12-26-a-busy-terminal-keeps-the-connection.md
type terminalStream struct {
	terminals  *terminal.Manager
	client     *wsClient
	terminalID string
	subID      string

	mu sync.Mutex
	// attached counts the subscriptions to the terminal. Output that an earlier one still delivers is part of the screen the latest began with.
	attached int
	// screen is the rest of the snapshot to send, and live the output since. The snapshot always goes out whole, or a terminal that never pauses would never show a complete screen.
	screen, live [][]byte
	liveBytes    int
	behind       bool
	// sending tells that a send is running or, at first, that the reply to the attach request has to go out before it.
	sending bool
	stopped bool
	detach  func()
}

// attachTerminal subscribes client to a terminal in place of its earlier subscription. The caller sends the reply and then runs send.
func (d *Daemon) attachTerminal(client *wsClient, terminalID string) (*terminalStream, protocol.TerminalInfo, error) {
	st := &terminalStream{terminals: d.terminals, client: client, terminalID: terminalID, subID: uuid.NewString(), sending: true}
	info, err := st.attach()
	if err != nil {
		return nil, info, err
	}
	client.onClose(terminalID, st.stop)
	return st, info, nil
}

// attach takes the terminal's screen and subscribes to what follows it.
func (st *terminalStream) attach() (protocol.TerminalInfo, error) {
	st.mu.Lock()
	st.attached++
	n := st.attached
	st.live, st.liveBytes, st.behind = nil, 0, false
	st.mu.Unlock()
	info, snap, detach, err := st.terminals.Attach(st.terminalID, st.subID, terminal.Subscriber{
		Client:   st.client.id,
		OnOutput: func(slot uint8, data []byte) { st.push(n, slot, data) },
	})
	if err != nil {
		return info, err
	}
	if n > 1 {
		snap = append([]byte(terminalReset), snap...)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.stopped {
		detach()
		return info, nil
	}
	st.detach = detach
	for part := range slices.Chunk(snap, maxTerminalFrame) {
		st.screen = append(st.screen, protocol.EncodeTerminalFrame(protocol.TerminalOpOutput, info.Slot, part))
	}
	return info, nil
}

// push queues output. It runs on the loop that reads the terminal, so it never waits, and data is reused after it returns.
func (st *terminalStream) push(attached int, slot uint8, data []byte) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if attached != st.attached || st.stopped || st.behind {
		return
	}
	if st.liveBytes+len(data) > protocol.TerminalSoftBackpressureBytes {
		st.live, st.liveBytes, st.behind = nil, 0, true
		return
	}
	if last := len(st.live) - 1; last >= 0 && len(st.live[last])+len(data) <= maxTerminalFrame {
		st.live[last] = append(st.live[last], data...)
	} else {
		st.live = append(st.live, protocol.EncodeTerminalFrame(protocol.TerminalOpOutput, slot, data))
	}
	st.liveBytes += len(data)
	if !st.sending {
		st.sending = true
		go st.send()
	}
}

// send passes on what is queued until nothing is left.
func (st *terminalStream) send() {
	cl := st.client
	for {
		for cl.termBytes.Load() >= terminalSendBytes || cl.bufBytes.Load() >= terminalRoomBytes || len(cl.sendCh) >= canvasSendBacklog {
			if cl.closedFlag.Load() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		st.mu.Lock()
		var frame []byte
		switch {
		case st.stopped:
			st.mu.Unlock()
			return
		case len(st.screen) > 0:
			frame, st.screen = st.screen[0], st.screen[1:]
		case st.behind:
			st.mu.Unlock()
			if _, err := st.attach(); err != nil {
				// The terminal is gone.
				return
			}
			continue
		case len(st.live) > 0:
			frame, st.live = st.live[0], st.live[1:]
			st.liveBytes -= len(frame) - 2
		default:
			st.screen, st.live, st.sending = nil, nil, false
			st.mu.Unlock()
			return
		}
		// Under the lock, so that nothing follows a stop.
		cl.enqueueFrame(outboundFrame{msgType: websocket.MessageBinary, data: frame, terminal: true})
		st.mu.Unlock()
	}
}

func (st *terminalStream) stop() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.stopped = true
	st.screen, st.live = nil, nil
	if st.detach != nil {
		st.detach()
	}
}
