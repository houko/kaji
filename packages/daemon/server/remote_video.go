//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os/exec"
	"runtime"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/daemon/nettunnel"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/remotevideo"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// startRemoteVideo makes video sessions available where the kaji CLI can serve them.
func (d *Daemon) startRemoteVideo(workerBin string) {
	d.remoteVideoTickets = nettunnel.NewService(nettunnel.Options{})
	d.remoteVideo = d.opts.RemoteDesktopVideo
	if d.remoteVideo != nil || d.opts.RemoteDesktopBackend != nil || workerBin == "" {
		return
	}
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		d.videoHost = &remotevideo.Host{Share: runtime.GOOS == "darwin", Command: func(ctx context.Context) *exec.Cmd {
			cmd := exec.CommandContext(ctx, workerBin, "_remote-video", "--sessions")
			hideWorkerWindow(cmd)
			return cmd
		}}
		d.remoteVideo = d.videoHost.Serve
	}
}

// remoteVideoOwner is what a ticket was issued for: a stream of a connected client.
type remoteVideoOwner struct {
	Client string
	Stream uint32
}

func (d *Daemon) issueRemoteVideoTicket(client *wsClient, data json.RawMessage) (*protocol.RemoteDesktopVideoTicket, error) {
	if d.remoteVideo == nil {
		return nil, errors.New("this computer has no video remote desktop")
	}
	var req protocol.RemoteDesktopVideoRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, err
	}
	if err := d.remoteDesktop.Admit(); err != nil {
		return nil, err
	}
	owner, err := json.Marshal(remoteVideoOwner{Client: client.id, Stream: req.StreamID})
	if err != nil {
		return nil, err
	}
	t := d.remoteVideoTickets.IssueTicket(string(owner))
	return &protocol.RemoteDesktopVideoTicket{Ticket: t.Ticket, ExpiresAt: t.ExpiresAt}, nil
}

// attachRemoteVideo redeems a remote_desktop_video_hello ticket and serves the video session on the socket until it ends.
func (d *Daemon) attachRemoteVideo(socket *wsClient, env protocol.Envelope) {
	var hello protocol.RemoteDesktopVideoHello
	_ = json.Unmarshal(env.Payload, &hello)
	var ticket remoteVideoOwner
	redeemed, ok := d.remoteVideoTickets.RedeemTicket(hello.Ticket)
	if ok {
		ok = json.Unmarshal([]byte(redeemed), &ticket) == nil
	}
	d.mu.Lock()
	owner := d.clients[ticket.Client]
	d.mu.Unlock()
	if !ok || owner == nil || d.remoteVideo == nil {
		_ = socket.transport.Close(websocket.StatusPolicyViolation, "remote desktop ticket is invalid, expired, or already used")
		return
	}
	d.releaseSocket(socket)
	stream := relay.NewStream(socket.transport)
	defer stream.Close()
	err := d.remoteDesktop.Video(remotedesktop.Owner{ClientID: owner.id, Name: owner.remoteDesktopName(), Send: owner.enqueueBinary}, ticket.Stream, func(ctx context.Context) error {
		// A client that left before its stream was listed was not there to stop it.
		d.mu.Lock()
		connected := d.clients[owner.id] == owner
		d.mu.Unlock()
		if !connected {
			return nil
		}
		return d.remoteVideo(ctx, stream)
	})
	if err != nil {
		log.Printf("remote desktop video: %v", err)
		owner.enqueueBinary(protocol.EncodeRemoteDesktopEnd(ticket.Stream, err.Error()))
	}
}

// releaseSocket takes a socket that carries another protocol from now on off the session clients; what it carries owns the transport.
func (d *Daemon) releaseSocket(client *wsClient) {
	d.removeClient(client)
	client.mu.Lock()
	defer client.mu.Unlock()
	if !client.closed {
		client.closed = true
	}
	client.closeSend()
}
