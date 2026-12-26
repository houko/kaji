package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// uiCaptureTimeout is how long an app may take to show a view, wait UICaptureMaxWaitMs and take its picture. The app gives up a little earlier with a reason of its own.
const uiCaptureTimeout = 40 * time.Second

var (
	errNoUIHost     = errors.New("no Kaji desktop app on this computer is connected to the daemon: start Kaji here, or update it if it is running already")
	errUIHostClosed = errors.New("the Kaji desktop app disconnected before it sent the picture")
	pngSignature    = []byte("\x89PNG\r\n\x1a\n")
)

// uiHost is a desktop app of this computer that takes pictures of its window.
type uiHost struct {
	client *wsClient
	app    protocol.UIHostRegistration
}

type pendingUICapture struct {
	host *uiHost
	done chan protocol.UICaptureResult // holds one result
}

// uiCaptures passes requests for pictures to the desktop apps connected from this computer. The zero value is ready to use.
type uiCaptures struct {
	mu      sync.Mutex
	hosts   map[int]*uiHost // by process ID
	pending map[string]pendingUICapture
}

// register adds an app, in place of an earlier connection of the same process, and returns what removes it.
func (u *uiCaptures) register(client *wsClient, app protocol.UIHostRegistration) func() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.hosts == nil {
		u.hosts = map[int]*uiHost{}
	}
	h := &uiHost{client: client, app: app}
	u.hosts[app.PID] = h
	return func() { u.remove(h) }
}

// remove forgets one registration and fails what it still had to answer. A later one of the same process stays.
func (u *uiCaptures) remove(h *uiHost) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.hosts[h.app.PID] == h {
		delete(u.hosts, h.app.PID)
	}
	for id, p := range u.pending {
		if p.host == h {
			delete(u.pending, id)
			p.done <- protocol.UICaptureResult{RequestID: id, Error: errUIHostClosed.Error()}
		}
	}
}

// begin picks the app with process ID pid, or the only one for 0, and opens a request to it.
func (u *uiCaptures) begin(pid int) (*uiHost, string, <-chan protocol.UICaptureResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.hosts) == 0 {
		return nil, "", nil, errNoUIHost
	}
	list := make([]string, 0, len(u.hosts))
	pids := make([]int, 0, len(u.hosts))
	for p := range u.hosts {
		pids = append(pids, p)
	}
	slices.Sort(pids)
	for _, p := range pids {
		list = append(list, strings.TrimSpace(fmt.Sprintf("%s %s", u.hosts[p].app.Name, u.hosts[p].app.AppVersion))+fmt.Sprintf(" (PID %d)", p))
	}
	if pid == 0 {
		if len(pids) > 1 {
			return nil, "", nil, fmt.Errorf("several Kaji apps are connected, choose one with --pid: %s", strings.Join(list, ", "))
		}
		pid = pids[0]
	}
	h, ok := u.hosts[pid]
	if !ok {
		return nil, "", nil, fmt.Errorf("no Kaji app with process ID %d is connected to the daemon, only %s", pid, strings.Join(list, ", "))
	}
	id := "uicap-" + uuid.NewString()
	done := make(chan protocol.UICaptureResult, 1)
	if u.pending == nil {
		u.pending = map[string]pendingUICapture{}
	}
	u.pending[id] = pendingUICapture{host: h, done: done}
	return h, id, done, nil
}

// finish hands a result to its request. It reports false when none waits for one from that connection.
func (u *uiCaptures) finish(client *wsClient, res protocol.UICaptureResult) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	p, ok := u.pending[res.RequestID]
	if !ok || p.host.client != client {
		return false
	}
	delete(u.pending, res.RequestID)
	p.done <- res
	return true
}

func (u *uiCaptures) cancel(id string) {
	u.mu.Lock()
	delete(u.pending, id)
	u.mu.Unlock()
}

// captureUI has a desktop app take a picture and waits for it.
func (d *Daemon) captureUI(req protocol.UICaptureRequest, timeout time.Duration) (*protocol.UICapture, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	host, id, done, err := d.uiCaptures.begin(req.PID)
	if err != nil {
		return nil, err
	}
	defer d.uiCaptures.cancel(id)
	if err := d.sendSessionEvent(host.client, protocol.MsgUICaptureExecuteEvent, protocol.UICaptureCommand{RequestID: id, UICaptureRequest: req}); err != nil {
		return nil, errUIHostClosed
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-done:
		switch {
		case res.Error != "":
			return nil, errors.New(res.Error)
		case res.Capture == nil || !bytes.HasPrefix(res.Capture.PNG, pngSignature):
			return nil, errors.New("the Kaji desktop app answered without a picture")
		case len(res.Capture.PNG) > protocol.UICaptureMaxBytes:
			return nil, errors.New("the picture is too large, ask for a part of the window with a region")
		}
		res.Capture.App, res.Capture.PID = host.app.Name, host.app.PID
		return res.Capture, nil
	case <-timer.C:
		return nil, fmt.Errorf("the Kaji desktop app (PID %d) sent no picture within %s", host.app.PID, timeout)
	}
}

func (d *Daemon) handleUICaptureRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgUIHostRegisterReq:
		var app protocol.UIHostRegistration
		err := json.Unmarshal(sm.Data, &app)
		switch {
		case err != nil:
		case app.PID <= 0 || strings.TrimSpace(app.Name) == "":
			err = errors.New("a desktop app registers with its process ID and name")
		case client.meta.transport != protocol.SessionTransportLocal:
			// The picture is of a screen of this computer. The window of an app elsewhere is none of its business.
			err = errors.New("only a desktop app on the daemon's computer can offer pictures of its window")
		default:
			if !client.onClose("ui-host", d.uiCaptures.register(client, app)) {
				return true
			}
		}
		d.sendSessionReply(client, protocol.MsgUIHostRegisterResp, sm.RequestID, rawJSONOKTrue, err)
		return true

	case protocol.MsgUICaptureReq:
		var req protocol.UICaptureRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgUICaptureResp, sm.RequestID, nil, err)
			return true
		}
		// The connection goes on with its other requests meanwhile.
		go func() {
			capture, err := d.captureUI(req, uiCaptureTimeout)
			d.sendSessionReply(client, protocol.MsgUICaptureResp, sm.RequestID, capture, err)
		}()
		return true

	case protocol.MsgUICaptureResultReq:
		var res protocol.UICaptureResult
		if err := json.Unmarshal(sm.Data, &res); err != nil {
			d.sendSessionReply(client, protocol.MsgUICaptureResultResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgUICaptureResultResp, sm.RequestID, map[string]bool{"accepted": d.uiCaptures.finish(client, res)}, nil)
		return true
	}
	return false
}
