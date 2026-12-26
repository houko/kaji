package sshtunnel

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyIDCommand(t *testing.T) {
	for _, tt := range []struct {
		name   string
		target Target
		key    string
		want   string
	}{
		{"defaults", Target{Host: "build-box"}, "id_ed25519.pub", "ssh-copy-id -i ~/.ssh/id_ed25519.pub build-box"},
		{"user and port", Target{Host: "dev@10.0.0.5", SSHPort: 2222}, "id_rsa.pub", "ssh-copy-id -i ~/.ssh/id_rsa.pub -p 2222 dev@10.0.0.5"},
		{"spaces", Target{Host: "dev user@build-box", SSHPort: 2222}, "id_my key.pub", "ssh-copy-id -i ~/.ssh/'id_my key.pub' -p 2222 'dev user@build-box'"},
		{"shell syntax", Target{Host: "dev@box;date"}, "id_ed25519.pub", "ssh-copy-id -i ~/.ssh/id_ed25519.pub 'dev@box;date'"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CopyIDCommand(tt.target, tt.key)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("command = %s, want %s", got, tt.want)
			}
		})
	}
	if _, err := CopyIDCommand(Target{Host: "a\x00b"}, "id_rsa.pub"); err == nil {
		t.Fatal("a host no shell can carry made a command")
	}
}

func TestUserPublicKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if got := UserPublicKey(); got != "" {
		t.Fatalf("public key without ~/.ssh = %q", got)
	}
	dir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ add, want string }{
		// A private key is never named, nor is what is not a key of the user.
		{"id_ed25519", ""},
		{"authorized_keys.pub", ""},
		{"id_work.pub", "id_work.pub"},
		{"id_rsa.pub", "id_rsa.pub"},
		{"id_ed25519.pub", "id_ed25519.pub"},
	} {
		if err := os.WriteFile(filepath.Join(dir, step.add), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := UserPublicKey(); got != step.want {
			t.Fatalf("public key after adding %s = %q, want %q", step.add, got, step.want)
		}
	}
}
