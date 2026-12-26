package sshtunnel

import (
	"slices"
	"strings"
	"testing"
)

func TestArgsMatchPaseoSSHTransport(t *testing.T) {
	args, err := Target{Host: "dev@build-box", SSHPort: 2222, DaemonPort: 7000}.Args()
	if err != nil {
		t.Fatal(err)
	}
	want := "-T -o BatchMode=yes -o ConnectTimeout=10 -o StrictHostKeyChecking=accept-new -o ClearAllForwardings=yes -o ExitOnForwardFailure=yes -p 2222 -W 127.0.0.1:7000 dev@build-box"
	if got := strings.Join(args, " "); got != want {
		t.Fatalf("args %q\nwant %q", got, want)
	}
	args, _ = Target{Host: "box"}.Args()
	if got := strings.Join(args[len(args)-3:], " "); got != "-W 127.0.0.1:6767 box" {
		t.Fatalf("default daemon port args %q", got)
	}
}

func TestValidateRejectsOptionInjection(t *testing.T) {
	for _, h := range []string{"", " ", "-oProxyCommand=x", "a b"} {
		if _, err := (Target{Host: h}).Args(); err == nil {
			t.Fatalf("host %q must be rejected", h)
		}
	}
	if _, err := (Target{Host: "h", SSHPort: 70000}).Args(); err == nil {
		t.Fatal("bad ssh port must be rejected")
	}
}

func TestParseURIRoundTrip(t *testing.T) {
	tg, err := ParseURI("ssh://dev@build-box:2222?daemonPort=7000")
	if err != nil {
		t.Fatal(err)
	}
	if tg.Host != "dev@build-box" || tg.SSHPort != 2222 || tg.DaemonPort != 7000 {
		t.Fatalf("parsed %+v", tg)
	}
	if tg.URI() != "ssh://dev@build-box:2222?daemonPort=7000" {
		t.Fatalf("uri %s", tg.URI())
	}
	bare, err := ParseURI("dev@box")
	if err != nil || bare.Host != "dev@box" || bare.DaemonPort != DefaultDaemonPort {
		t.Fatalf("bare %+v %v", bare, err)
	}
	for _, bad := range []string{"ssh://u:pw@h", "ssh://h/path", "ssh://h?x=1", "ssh://h?daemonPort=0"} {
		if _, err := ParseURI(bad); err == nil {
			t.Fatalf("%s must be rejected", bad)
		}
	}
}

func TestPinnedTargetTrustsOnlyItsOwnKeys(t *testing.T) {
	pinned := Target{Host: "kaji@203.0.113.7", DaemonPort: DefaultDaemonPort, IdentityFile: "/home/me/.kaji/cloud/a b/id_ed25519", KnownHostsFile: "/home/me/.kaji/cloud/a b/known_hosts"}
	back, err := ParseURI(pinned.URI())
	if err != nil || back != pinned {
		t.Fatalf("ParseURI(%q) = %+v, %v", pinned.URI(), back, err)
	}
	tunnel, err := pinned.Args()
	if err != nil {
		t.Fatal(err)
	}
	command, err := pinned.sshArgs("true")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{tunnel, command} {
		for _, want := range []string{
			"StrictHostKeyChecking=yes", "GlobalKnownHostsFile=/dev/null", "IdentitiesOnly=yes", "IdentityAgent=none", "UpdateHostKeys=no",
			`IdentityFile="/home/me/.kaji/cloud/a b/id_ed25519"`, `UserKnownHostsFile="/home/me/.kaji/cloud/a b/known_hosts"`,
		} {
			if !slices.Contains(args, want) {
				t.Errorf("%q lacks %s", args, want)
			}
		}
		if slices.Contains(args, "StrictHostKeyChecking=accept-new") {
			t.Errorf("%q trusts an unknown host key", args)
		}
	}
}

func TestPinnedTargetRejectsPathsSSHWouldInterpret(t *testing.T) {
	for _, path := range []string{"relative/key", `/tmp/a" -o ProxyCommand=x`, "/tmp/%h", "/tmp/${HOME}", "/tmp/a\nb"} {
		if _, err := (Target{Host: "box", IdentityFile: path, KnownHostsFile: "/tmp/known"}).Normalize(); err == nil {
			t.Errorf("identity file %q was accepted", path)
		}
		if _, err := (Target{Host: "box", IdentityFile: "/tmp/key", KnownHostsFile: path}).Normalize(); err == nil {
			t.Errorf("known hosts file %q was accepted", path)
		}
	}
	if _, err := ParseURI("ssh://box?identityFile=/tmp/key"); err == nil {
		t.Error("an identity without pinned host keys was accepted")
	}
}
