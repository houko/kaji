//go:build !js

package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (d *Daemon) handleCreateDemoWorkspace(ctx context.Context, client *wsClient, sm protocol.SessionMessage) {
	dir := filepath.Join(os.TempDir(), "kaji-demo-"+uuid.NewString()[:6])
	if err := os.MkdirAll(dir, 0o755); err != nil {
		d.sendSessionReply(client, protocol.MsgCreateDemoWorkspaceResp, sm.RequestID, nil, err)
		return
	}
	seedDemoGitRepo(ctx, dir)
	resp, err := d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "kaji-demo",
		CreatedBy:      workspaceCreator(client),
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"},
		InitialPrompt:  "Inspect the demo workspace and summarize the files.",
	})
	d.sendSessionReply(client, protocol.MsgCreateDemoWorkspaceResp, sm.RequestID, resp, err)
}

func seedDemoGitRepo(ctx context.Context, dir string) {
	run := func(args ...string) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Kaji",
			"GIT_AUTHOR_EMAIL=kaji@example.com",
			"GIT_COMMITTER_NAME=Kaji",
			"GIT_COMMITTER_EMAIL=kaji@example.com",
		)
		_ = cmd.Run()
	}

	_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/kaji-demo\n\ngo 1.27\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"Hello from Kaji!\")\n}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Kaji Demo Workspace\n\nExplore chat streaming, split panes, terminal, editor, diff review, and Git graph.\n"), 0o644)

	run("init", "-b", "main")
	run("add", "-A")
	run("commit", "-m", "chore: bootstrap kaji demo workspace")

	// Second commit adding a helper function so the Git commit graph has real history.
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport \"fmt\"\n\nfunc greet(name string) string {\n\treturn fmt.Sprintf(\"Hello, %s!\", name)\n}\n\nfunc main() {\n\tfmt.Println(greet(\"Kaji\"))\n}\n"), 0o644)
	run("add", "main.go")
	run("commit", "-m", "feat: extract greeting helper for demo")

	// Unstaged edit + new file so Diff view and Explorer Git badges have live changes immediately.
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc greet(name string) string {\n\tif name == \"\" {\n\t\tname = \"Kaji\"\n\t}\n\treturn fmt.Sprintf(\"Hello, %s!\", name)\n}\n\nfunc main() {\n\ttarget := \"Kaji\"\n\tif len(os.Args) > 1 {\n\t\ttarget = os.Args[1]\n\t}\n\tfmt.Println(greet(target))\n}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "notes.md"), []byte("## Review Notes\n\n- Added CLI argument support to `main.go`\n- Ready for inline diff review and commit\n"), 0o644)
}
