//go:build !js

package fixture

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MirrorSeed is a laptop daemon linked to a build server whose workspace has an unpushed commit and uncommitted work, and the laptop's own clean checkout of the same repository as a workspace.
type MirrorSeed struct {
	RemoteWS protocol.Workspace
	LocalWS  protocol.Workspace
	Source   string
	Checkout string
}

func SeedWorkspaceMirror(t *testing.T, local, remote *server.Daemon) MirrorSeed {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "mirror-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	var s MirrorSeed
	origin := filepath.Join(root, "billing-api.git")
	s.Source = filepath.Join(root, "build", "billing-api")
	s.Checkout = filepath.Join(root, "laptop", "billing-api")
	MoveGit(t, root, "init", "--quiet", "--bare", "-b", "main", origin)
	MoveGit(t, root, "clone", "--quiet", origin, s.Source)
	MoveGit(t, s.Source, "config", "user.email", "dev@example.com")
	MoveGit(t, s.Source, "config", "user.name", "Demo Dev")
	for name, body := range map[string]string{"invoice.go": "package billing\n", ".gitignore": ".env\n"} {
		if err := os.WriteFile(filepath.Join(s.Source, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	MoveGit(t, s.Source, "add", ".")
	MoveGit(t, s.Source, "commit", "--quiet", "-m", "initial")
	MoveGit(t, s.Source, "push", "--quiet", "origin", "main")
	MoveGit(t, root, "clone", "--quiet", origin, s.Checkout)
	MoveGit(t, s.Source, "switch", "--quiet", "-c", "feature/retry-invoices")
	if err := os.WriteFile(filepath.Join(s.Source, "retry.go"), []byte("package billing\n\nfunc Retry() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	MoveGit(t, s.Source, "add", ".")
	MoveGit(t, s.Source, "commit", "--quiet", "-m", "retry failed invoices")
	if err := os.WriteFile(filepath.Join(s.Source, "invoice.go"), []byte("package billing\n\nconst MaxRetries = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	remoteCli := client.New(client.Options{URL: remote.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := remoteCli.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer remoteCli.Close()
	rproj, err := remoteCli.CreateProject(ctx, protocol.CreateProjectRequest{Path: s.Source, Name: "billing-api"})
	if err != nil {
		t.Fatal(err)
	}
	rws, err := remoteCli.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: rproj.ID, Cwd: s.Source, Title: "Retry failed invoices"})
	if err != nil {
		t.Fatal(err)
	}
	s.RemoteWS = rws.Workspace

	cl := client.New(client.Options{URL: local.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: remote.WSURL()}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		hosts, err := cl.ListHubHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(hosts) == 1 && hosts[0].Status == "online" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("host link never came online: %+v", hosts)
		}
		time.Sleep(50 * time.Millisecond)
	}
	lproj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: s.Checkout, Name: "billing-api"})
	if err != nil {
		t.Fatal(err)
	}
	lws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: lproj.ID, Cwd: s.Checkout, Title: "billing-api checkout"})
	if err != nil {
		t.Fatal(err)
	}
	s.LocalWS = lws.Workspace
	return s
}
