package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoProjects is the folder of the sample projects in the home of the demo.
const demoProjects = "projects"

// demoTasks leave a session in each state the control room lists: two that wait for an answer, two at work and one that is done. The words the built-in demo provider reacts to are "permission", "question" and "hang forever".
var demoTasks = []struct{ project, title, prompt string }{
	{"calendar", "Fix login 401", "Fix the expired session, then ask permission to verify it"},
	{"calendar", "Choose the storage", "Ask me a question about where the calendar keeps its events"},
	{"calendar", "Watch the build log", "Follow the build log and report failures (hang forever)"},
	{"storefront", "Watch the metrics", "Follow the checkout metrics (hang forever)"},
	{"storefront", "Checkout page", "Summarize the checkout page"},
}

// NewDemoCmd returns `kaji demo`, a host with sample work that runs no real session and is gone when the command ends.
func NewDemoCmd() *cobra.Command {
	var lan bool
	cmd := &cobra.Command{
		Use:   "demo",
		Short: "Run a demo host with sample work, for trying Kaji on this computer or a phone",
		Long:  "Run an isolated demo host with sample projects and sessions until Ctrl+C. Only the built-in demo provider runs, so no agent account is used, and none of your projects or settings are read. Its data is deleted when the command ends, unless --home names a folder to keep it in.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runDemo(ctx, cmdutil.FlagHome, lan, func(d *server.Daemon, inv protocol.CreateInvitationResponse) {
				cmdutil.PrintOutput(map[string]any{"url": d.WSURL(), "offer": inv.Offer, "link": inv.Link, "expiresAt": inv.Invitation.ExpiresAt}, func() {
					fmt.Printf("Kaji demo host on %s\n", d.WSURL())
					if lan {
						if qr, err := cmdutil.TerminalQR(inv.Link); err == nil {
							fmt.Print(qr)
						}
						fmt.Printf("Scan it with Kaji on a phone in the same network, or paste the link there. It pairs one device, until %s.\n", inv.Invitation.ExpiresAt.Local().Format("15:04"))
					}
					fmt.Printf("%s\nPress Ctrl+C to stop.\n", inv.Link)
				})
			})
		},
	}
	cmd.Flags().BoolVar(&lan, "lan", false, "Let a phone in the same local network connect. The connection is not encrypted, so use it only in a network you trust")
	return cmd
}

// runDemo runs the demo host until ctx ends or a client shuts it down, and calls ready once its sample work exists.
func runDemo(ctx context.Context, home string, lan bool, ready func(*server.Daemon, protocol.CreateInvitationResponse)) error {
	if home == "" {
		dir, err := os.MkdirTemp("", "kaji-demo-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		home = dir
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return err
	}
	host := "127.0.0.1"
	if lan {
		if host, err = lanAddress(); err != nil {
			return err
		}
	}
	exe, _ := os.Executable()
	done := make(chan struct{}, 1)
	d, err := server.Start(server.Options{
		HomeDir:        home,
		ListenAddr:     net.JoinHostPort(host, "0"),
		WorkerBinary:   exe,
		StudioPractice: true,
		PracticeLAN:    lan,
		OnLifecycle: func(server.LifecycleIntent) {
			select {
			case done <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		return err
	}
	defer d.Close()
	if err := seedDemo(ctx, d, home); err != nil {
		return fmt.Errorf("create the sample work: %w", err)
	}
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator, Label: "Demo", TTLSeconds: int(time.Hour / time.Second)})
	if err != nil {
		return err
	}
	ready(d, inv)
	select {
	case <-ctx.Done():
	case <-done:
	}
	return nil
}

// lanAddress returns this computer's address in its local network.
func lanAddress() (string, error) {
	// A UDP dial sends nothing. It only picks the address the default route uses.
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return "", errors.New("this computer has no local network connection")
	}
	defer conn.Close()
	ip := conn.LocalAddr().(*net.UDPAddr).IP
	if !ip.IsPrivate() {
		return "", fmt.Errorf("%s is not a private network address", ip)
	}
	return ip.String(), nil
}

// seedDemo creates the sample projects and their sessions, once per home.
func seedDemo(ctx context.Context, d *server.Daemon, home string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "kaji-demo", AuthToken: config.ReadLocalCredential(home)}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		return err
	}
	defer cl.Close()
	projects, err := cl.ListProjects(ctx)
	if err != nil {
		return err
	}
	// The Studio rehearsal adds a project of its own while the daemon starts, sometimes before this.
	if slices.ContainsFunc(projects, func(p protocol.Project) bool { return filepath.Base(filepath.Dir(p.Path)) == demoProjects }) {
		return nil
	}
	created := map[string]bool{}
	for _, t := range demoTasks {
		dir := filepath.Join(home, demoProjects, t.project)
		if !created[t.project] {
			if err := demoRepo(ctx, dir); err != nil {
				return err
			}
			if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir}); err != nil {
				return err
			}
			created[t.project] = true
		}
		if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: t.title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: t.prompt}); err != nil {
			return err
		}
	}
	return nil
}

// demoRepo creates a git repository with one commit in dir, without the identity, signing or hooks of the user's own git settings.
func demoRepo(ctx context.Context, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+filepath.Base(dir)+"\n"), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "Start the project"}} {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_AUTHOR_NAME=Kaji Demo", "GIT_AUTHOR_EMAIL=demo@example.com", "GIT_COMMITTER_NAME=Kaji Demo", "GIT_COMMITTER_EMAIL=demo@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w\n%s", args[0], err, out)
		}
	}
	return nil
}
