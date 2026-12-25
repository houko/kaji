package state

import (
	"context"
	"errors"
	"runtime"

	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// SSHJoin is the first connection to the SSH host the add dialog has saved. It outlives the dials in the background, which go on after one has failed.
type SSHJoin struct {
	HostID     string
	Name       string
	Connecting bool
	Connected  bool
	// ErrCode is the typed failure (sshtunnel.BootstrapErrorCode), Help what brings the host back when ErrCode does not tell, and Err what ssh or the daemon said.
	ErrCode string
	Help    string
	Err     string
	// PasswordRefused is on when the daemon answered and does not take the password.
	PasswordRefused bool
	// Command lets ssh sign in to a host that refused it: it installs the public key of this computer there, or makes one first when KeyMissing is on.
	Command    string
	KeyMissing bool
}

// Failed reports a connection that did not come about.
func (j SSHJoin) Failed() bool { return j.HostID != "" && !j.Connecting && !j.Connected }

// NeedsInstall reports a host that ssh reaches and that does not run Kaji.
func (j SSHJoin) NeedsInstall() bool {
	return j.ErrCode == string(sshtunnel.ErrDaemonNotRunning)
}

// JoinSSHHost is AddSSHHost for the add dialog, which stays open until the host has answered: SSHSetup.Join follows the connection.
func (s *AppState) JoinSSHHost(name, target string, sshPort, daemonPort int, password string) error {
	if err := s.AddSSHHost(name, target, sshPort, daemonPort, password); err != nil {
		return err
	}
	s.ResetSSHSetup()
	host := s.dialed.GetUntracked()
	s.SSHSetup.Join.Set(SSHJoin{HostID: host.ID, Name: host.Name, Connecting: true})
	return nil
}

// sshJoinDialing follows a dial that the user or a finished setup asked for.
func (s *AppState) sshJoinDialing(hostID string) {
	if j := s.SSHSetup.Join.GetUntracked(); j.HostID != "" && j.HostID == hostID {
		s.SSHSetup.Join.Set(SSHJoin{HostID: j.HostID, Name: j.Name, Connecting: true})
	}
}

// leaveSSHJoin stops waiting for the current host as the app leaves it for another one: its dial ends without an answer.
func (s *AppState) leaveSSHJoin() {
	if j := s.SSHSetup.Join.GetUntracked(); j.HostID != "" && j.HostID == s.ActiveHostID.GetUntracked() {
		s.SSHSetup.Join.Set(SSHJoin{})
	}
}

// sshJoinFailed follows a dial of host that failed with err; cause carries ssh's own words when it has any, and help what brings the host back.
func (s *AppState) sshJoinFailed(host HostEntry, help string, err, cause error) {
	j := s.SSHSetup.Join.GetUntracked()
	if j.HostID == "" || j.HostID != host.ID {
		return
	}
	next := SSHJoin{HostID: j.HostID, Name: j.Name, Help: help, Err: dialReason(cause), PasswordRefused: helloRefused(err)}
	code, ok := sshtunnel.ClassifySSHFailure(cause.Error())
	if !ok && errors.Is(cause, context.DeadlineExceeded) {
		// ssh waits as long as the app does for a host that says nothing at all.
		code = sshtunnel.ErrUnreachable
	}
	next.ErrCode = string(code)
	// Windows has no ssh-copy-id.
	if code == sshtunnel.ErrAuthFailed && runtime.GOOS != "windows" {
		key := sshtunnel.UserPublicKey()
		if next.KeyMissing = key == ""; next.KeyMissing {
			next.Command = sshtunnel.KeygenCommand
		} else if command, err := sshtunnel.CopyIDCommand(host.sshTarget(), key); err == nil {
			next.Command = command
		}
	}
	s.SSHSetup.Join.Set(next)
}

// sshJoinConnected follows a dial that reached its host.
func (s *AppState) sshJoinConnected(hostID string) {
	if j := s.SSHSetup.Join.GetUntracked(); j.HostID != "" && j.HostID == hostID {
		s.SSHSetup.Join.Set(SSHJoin{HostID: j.HostID, Name: j.Name, Connected: true})
		s.finishSSHJoin()
	}
}

// finishSSHJoin closes the add dialog once its host is connected. A retry in the background can connect while the setup is still at work; closing would cancel it, and a setup that failed keeps its reason on screen.
func (s *AppState) finishSSHJoin() {
	run := s.SSHSetup.Run.GetUntracked()
	if !s.SSHSetup.Join.GetUntracked().Connected || run.Running || run.Err != "" {
		return
	}
	s.ResetSSHSetup()
	s.AddHostOpen.Set(false)
}
