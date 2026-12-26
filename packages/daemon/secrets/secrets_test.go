//go:build !js

package secrets

import (
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSealRoundTripAndKeyFile(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := NewService(st, home)
	if _, err := svc.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "API_KEY", Value: "sk-live-0123456789"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(home, KeyFileName))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("key file mode = %o, want 600", perm)
	}
	rows, _ := st.ListSecrets(string(protocol.SecretScopeDaemon), "")
	if len(rows) != 1 || strings.Contains(string(rows[0].Ciphertext), "sk-live") {
		t.Fatalf("stored row is not sealed: %+v", rows)
	}

	// A fresh service over the same home reads the same key.
	env, err := NewService(st, home).Env("")
	if err != nil || env["API_KEY"] != "sk-live-0123456789" {
		t.Fatalf("env after reopening = %v, %v", env, err)
	}
}

func TestWrongKeyFailsClosed(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := NewService(st, home).Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "API_KEY", Value: "sk-live-0123456789"}); err != nil {
		t.Fatal(err)
	}
	// Another host's key over the same rows.
	other := NewService(st, t.TempDir())
	env, err := other.Env("")
	if !errors.Is(err, ErrUnreadable) {
		t.Fatalf("env error = %v, want ErrUnreadable", err)
	}
	if _, ok := env["API_KEY"]; ok {
		t.Fatal("unreadable secret was injected")
	}
	if r := other.Redactor(""); r != nil {
		t.Fatal("redactor built from an unreadable secret")
	}

	// A sealed value moved onto another name does not open either.
	rows, _ := st.ListSecrets(string(protocol.SecretScopeDaemon), "")
	moved := rows[0]
	moved.Name = "OTHER_KEY"
	if _, err := st.UpsertSecret(moved); err != nil {
		t.Fatal(err)
	}
	env, err = NewService(st, home).Env("")
	if !errors.Is(err, ErrUnreadable) || env["OTHER_KEY"] != "" || env["API_KEY"] == "" {
		t.Fatalf("moved ciphertext: env %v, err %v", env, err)
	}
}

func TestLayeringByScope(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	proj, _ := st.SaveProject(protocol.Project{ID: "prj-1", Path: "/demo", Name: "demo"})
	ws, _ := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", ProjectID: proj.ID, Cwd: "/demo"})
	svc := NewService(st, home)
	for _, req := range []protocol.SecretSetRequest{
		{Scope: protocol.SecretScopeDaemon, Name: "TOKEN", Value: "daemon-value-1"},
		{Scope: protocol.SecretScopeDaemon, Name: "ONLY_DAEMON", Value: "daemon-only-1"},
		{Scope: protocol.SecretScopeProject, ScopeID: proj.ID, Name: "TOKEN", Value: "project-value-1"},
		{Scope: protocol.SecretScopeWorkspace, ScopeID: ws.ID, Name: "TOKEN", Value: "workspace-value-1"},
	} {
		if _, err := svc.Set(req); err != nil {
			t.Fatal(err)
		}
	}
	env, err := svc.Env(ws.ID)
	if err != nil || env["TOKEN"] != "workspace-value-1" || env["ONLY_DAEMON"] != "daemon-only-1" {
		t.Fatalf("env = %v, %v", env, err)
	}
	eff, _ := svc.Effective(ws.ID)
	if len(eff) != 2 || eff[1].Name != "TOKEN" || eff[1].Scope != protocol.SecretScopeWorkspace {
		t.Fatalf("effective = %+v", eff)
	}
	// Every value in scope is masked, the hidden weaker ones too.
	got := svc.Redactor(ws.ID).Redact("daemon-value-1 project-value-1 workspace-value-1")
	if got != "[REDACTED:TOKEN] [REDACTED:TOKEN] [REDACTED:TOKEN]" {
		t.Fatalf("redacted = %q", got)
	}
	if got := svc.Redactor(ws.ID, "TOKEN").Redact("daemon-value-1 workspace-value-1 daemon-only-1"); got != "daemon-value-1 workspace-value-1 [REDACTED:ONLY_DAEMON]" {
		t.Fatalf("redacted except TOKEN = %q", got)
	}
	if _, err := svc.Delete(protocol.SecretScopeWorkspace, ws.ID, "TOKEN"); err != nil {
		t.Fatal(err)
	}
	if env, _ := svc.Env(ws.ID); env["TOKEN"] != "project-value-1" {
		t.Fatalf("after deleting the workspace secret TOKEN = %q", env["TOKEN"])
	}
	if got := svc.Redactor(ws.ID).Redact("workspace-value-1"); got != "workspace-value-1" {
		t.Fatalf("deleted value still masked: %q", got)
	}
}

func TestRedactorEncodingsAndOverlaps(t *testing.T) {
	r := NewRedactor(map[string]string{"KEY": "s3cr3t/value+1", "LONG_KEY": "s3cr3t/value+1-extended", "OTHER": "abcd", "DB": "p@ss$word"})
	for in, want := range map[string]string{
		"token s3cr3t/value+1 end":                                  "token [REDACTED:KEY] end",
		"s3cr3t/value+1-extended":                                   "[REDACTED:LONG_KEY]",
		base64.StdEncoding.EncodeToString([]byte("s3cr3t/value+1")): "[REDACTED:KEY]",
		"Authorization: Basic " + base64.URLEncoding.EncodeToString([]byte("s3cr3t/value+1")): "Authorization: Basic [REDACTED:KEY]",
		"?k=" + url.QueryEscape("s3cr3t/value+1"):                                             "?k=[REDACTED:KEY]",
		"postgres://me:p%40ss$word@db":                                                        "postgres://me:[REDACTED:DB]@db",
		"abcdabcd":                                                                            "[REDACTED:OTHER][REDACTED:OTHER]",
	} {
		if got := r.Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
	if NewRedactor(nil) != nil || NewRedactor(map[string]string{"X": "abc"}) != nil {
		t.Fatal("a redactor without maskable values should be nil")
	}
	var none *Redactor
	if none.Redact("text") != "text" || none.NewStream().Write("text") != "text" {
		t.Fatal("nil redactor changed text")
	}
}

// stream feeds pieces through a Stream and returns what it emitted per piece and in total.
func stream(r *Redactor, pieces ...string) ([]string, string) {
	st := r.NewStream()
	var out []string
	var all strings.Builder
	for _, p := range pieces {
		e := st.Write(p)
		out = append(out, e)
		all.WriteString(e)
	}
	f := st.Flush()
	out = append(out, f)
	all.WriteString(f)
	return out, all.String()
}

func TestStreamCatchesValueSplitAcrossDeltas(t *testing.T) {
	r := NewRedactor(map[string]string{"API_KEY": "sk-live-0123456789"})
	emitted, all := stream(r, "the key is sk-li", "ve-01234", "56789, done")
	if all != "the key is [REDACTED:API_KEY], done" {
		t.Fatalf("stream = %q", all)
	}
	for _, e := range emitted {
		for _, frag := range []string{"sk-li", "ve-01234", "56789"} {
			if strings.Contains(e, frag) {
				t.Fatalf("piece %q leaks %q", e, frag)
			}
		}
	}
	if emitted[0] != "the key is " {
		t.Fatalf("first piece = %q, want the text before the possible value", emitted[0])
	}
}

func TestStreamMatchesWholeTextRedaction(t *testing.T) {
	r := NewRedactor(map[string]string{"A": "ABCD", "B": "CDXY", "SHORT": "ABCE", "LONG": "ABCDEF"})
	for _, pieces := range [][]string{
		{"xAB", "CD", "zz"},
		{"xABC", "DEF", "!"},
		{"ABCDXY", ""},
		{"A", "B", "C", "E", "F"},
		{"CDX", "Y and ABCD"},
	} {
		whole := r.Redact(strings.Join(pieces, ""))
		if _, all := stream(r, pieces...); all != whole {
			t.Errorf("stream %q = %q, want %q", pieces, all, whole)
		}
	}
}

func TestInternalSecretsIsolated(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := NewService(st, home)
	if err := svc.SetInternal("kaji.studio.google.workspace.v1", `{"token":"secret-oauth"}`); err != nil {
		t.Fatal(err)
	}
	got, ok, err := svc.GetInternal("kaji.studio.google.workspace.v1")
	if err != nil || !ok || got != `{"token":"secret-oauth"}` {
		t.Fatalf("GetInternal = %q, %v, %v", got, ok, err)
	}
	if list, err := svc.List(protocol.SecretScopeDaemon, ""); err != nil || len(list) != 0 {
		t.Fatalf("internal secret leaked into List: %+v, %v", list, err)
	}
	if env, err := svc.Env(""); err != nil || len(env) != 0 {
		t.Fatalf("internal secret leaked into Env: %+v, %v", env, err)
	}
	if err := svc.DeleteInternal("kaji.studio.google.workspace.v1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := svc.GetInternal("kaji.studio.google.workspace.v1"); err != nil || ok {
		t.Fatalf("internal secret survived delete: ok=%v err=%v", ok, err)
	}
}

// The daemon logs the error, and `kaji secret set NAME=value` sends the value as part of the name.
func TestRefusedNameIsNotRepeated(t *testing.T) {
	err := ValidateSet(protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "TOKEN=s3cr3t-value", Value: "a long value"})
	if err == nil || strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("error = %v", err)
	}
}
