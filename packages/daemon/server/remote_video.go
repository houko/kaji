//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/daemon/nettunnel"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// remoteVideoStop is how long a video worker gets to let go of held keys before it is killed.
const remoteVideoStop = 2 * time.Second

// startRemoteVideo makes video sessions available where the kaji CLI can serve them. Each runs in a process of its own: it calls the system's encoders and FFmpeg, whose crash must not take the sessions down with the daemon.
func (d *Daemon) startRemoteVideo(workerBin string) {
	d.remoteVideoTickets = nettunnel.NewService(nettunnel.Options{})
	d.remoteVideo = d.opts.RemoteDesktopVideo
	if d.remoteVideo != nil || d.opts.RemoteDesktopBackend != nil || workerBin == "" {
		return
	}
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		d.remoteVideo = func(ctx context.Context, stream io.ReadWriteCloser) error {
			return runVideoWorker(ctx, stream, workerBin, "_remote-video")
		}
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
	d.mu.Lock()
	delete(d.clients, client.id)
	d.mu.Unlock()
	client.mu.Lock()
	defer client.mu.Unlock()
	if !client.closed {
		client.closed = true
		close(client.sendCh)
	}
}

// runVideoWorker serves stream from a worker process that speaks on its stdin and stdout, until either end closes or ctx ends.
func runVideoWorker(ctx context.Context, stream io.ReadWriteCloser, bin string, args ...string) error {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(wctx, bin, args...)
	hideWorkerWindow(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr := &tailWriter{}
	cmd.Stderr = stderr
	// The worker ends its session, releasing held keys, once its input closes.
	cmd.Cancel = in.Close
	cmd.WaitDelay = remoteVideoStop
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(in, stream)
		cancel()
	}()
	// Reading must end before Wait, which closes the pipe.
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		_, _ = io.Copy(stream, out)
		cancel()
	}()
	select {
	case <-copied:
	case <-wctx.Done():
		_ = stream.Close()
		select {
		case <-copied:
		case <-time.After(remoteVideoStop):
		}
	}
	stopped := ctx.Err() != nil
	err = cmd.Wait()
	if msg := stderr.last(); err != nil && msg != "" && !stopped {
		return fmt.Errorf("%s", msg)
	}
	if stopped || errors.Is(err, context.Canceled) || errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

// tailWriter keeps the end of a worker's error output.
type tailWriter struct{ buf []byte }

func (t *tailWriter) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - 4096; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(p), nil
}

// last is the last line written.
func (t *tailWriter) last() string {
	s := strings.TrimSpace(string(t.buf))
	return strings.TrimSpace(s[strings.LastIndexByte(s, '\n')+1:])
}
