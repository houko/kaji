package sshtunnel

import (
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
