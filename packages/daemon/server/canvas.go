//go:build !js

package server

import (
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// canvasSendBacklog is how many unsent messages a client may have before its canvas frames wait. It is far below the size of the send queue, so a slow link never loses its connection over a picture; a viewer that stays behind gets the whole picture again.
const canvasSendBacklog = 64

func (d *Daemon) handleCanvasRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgCanvasWatchReq:
		var req protocol.CanvasRequest
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.watchCanvas(client, req.SessionID)
		}
		d.sendSessionReply(client, protocol.MsgCanvasWatchResp, sm.RequestID, req, err)
	case protocol.MsgCanvasUnwatchReq:
		var req protocol.CanvasRequest
		err := json.Unmarshal(sm.Data, &req)
		client.setCanvasStop(req.SessionID, nil)
		d.sendSessionReply(client, protocol.MsgCanvasUnwatchResp, sm.RequestID, req, err)
	default:
		return false
	}
	return true
}

// setCanvasStop replaces what ends the client's watch of a session's canvas. It returns false when the client is gone.
func (c *wsClient) setCanvasStop(sessionID string, stop func()) bool {
	c.mu.Lock()
	prev, closed := c.canvasStops[sessionID], c.closed
	delete(c.canvasStops, sessionID)
	if stop != nil && !closed {
		if c.canvasStops == nil {
			c.canvasStops = make(map[string]func())
		}
		c.canvasStops[sessionID] = stop
	}
	c.mu.Unlock()
	if prev != nil {
		prev()
	}
	return !closed
}

// watchCanvas streams a session's canvas to client until it unwatches or disconnects.
func (d *Daemon) watchCanvas(client *wsClient, sessionID string) error {
	board, err := d.canvases.Get(sessionID)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	if !client.setCanvasStop(sessionID, func() { close(done) }) {
		return nil
	}
	go func() {
		frames, stop := board.Watch()
		defer func() { stop() }()
		for {
			select {
			case <-done:
				return
			case f, ok := <-frames:
				if !ok {
					frames, stop = board.Watch()
					continue
				}
				d.sendEvent(client, protocol.MsgCanvasFrameEvent, protocol.CanvasFrameEvent{SessionID: sessionID, Frame: f})
			}
			for len(client.sendCh) > canvasSendBacklog {
				select {
				case <-done:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		}
	}()
	return nil
}
