package lab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func Command() *cobra.Command {
	cmd := &cobra.Command{Use: "lab", Short: "Manage isolated, local-only Kaji development releases"}
	var base string
	cmd.PersistentFlags().StringVar(&base, "root", "", "Parent of the isolated development channel")
	location := func() (string, error) {
		if base == "" {
			home, err := os.UserConfigDir()
			if err != nil {
				return "", err
			}
			base = filepath.Join(home, "KajiLab")
		}
		return os.Hostname()
	}
	var follow bool
	var interval time.Duration
	watcher := &cobra.Command{Use: "watch", Short: "Reconcile idle task groups until interrupted", Args: cobra.NoArgs, RunE: func(c *cobra.Command, args []string) error {
		machine, err := location()
		if err != nil {
			return err
		}
		ctx, cancel := signal.NotifyContext(c.Context(), os.Interrupt)
		defer cancel()
		return watch(ctx, base, machine, follow, interval, c.OutOrStdout())
	}}
	watcher.Flags().DurationVar(&interval, "interval", 10*time.Second, "Time between passes")
	watcher.Flags().BoolVar(&follow, "follow-latest", false, "Trust and trial each new local lab pack automatically, including the latest on disk")
	cmd.AddCommand(watcher)
	add := func(use, help string, n int, run func(context.Context, *Lab, []string) (any, error)) *cobra.Command {
		sub := &cobra.Command{Use: use, Short: help, Args: cobra.ExactArgs(n), RunE: func(c *cobra.Command, args []string) error {
			machine, err := location()
			if err != nil {
				return err
			}
			l, err := waitLab(c.Context(), base, machine)
			if err != nil {
				return err
			}
			defer l.lock.Release()
			ctx, cancel := context.WithTimeout(c.Context(), 15*time.Minute)
			defer cancel()
			v, err := run(ctx, l, args)
			if v != nil && (err == nil || c.Name() == "sync") {
				return errors.Join(err, json.NewEncoder(c.OutOrStdout()).Encode(v))
			}
			return err
		}}
		cmd.AddCommand(sub)
		return sub
	}
	add("pack REVISION", "Build both executables from a local Git commit and return their approval digest", 1, func(ctx context.Context, l *Lab, args []string) (any, error) {
		// Packing only publishes immutable files and an atomic latest pointer. Leave the task registry available during compilation.
		l.lock.Release()
		id, err := l.Pack(ctx, "", args[0])
		if err != nil {
			return nil, err
		}
		m, err := l.Verify(id)
		return map[string]any{"digest": id, "manifest": m}, err
	})
	add("activate APPROVED_DIGEST", "Trial the approved build and use it for new groups", 1, func(ctx context.Context, l *Lab, args []string) (any, error) {
		err := l.activate(ctx, args[0])
		return l.Active, err
	})
	add("sync", "Move idle groups to the active release and replay pending receipts", 0, func(ctx context.Context, l *Lab, args []string) (any, error) {
		rows, err := l.syncGroups(ctx)
		return syncResult{l.Active, l.Failed, rows}, err
	})
	var apply bool
	prune := add("prune", "List unreferenced development builds eligible for removal", 0, func(_ context.Context, l *Lab, _ []string) (any, error) {
		return l.prune(apply)
	})
	prune.Flags().BoolVar(&apply, "apply", false, "Remove the listed builds, preserving task data and rollback versions")
	add("rollback", "Trial the previous build and make it active for new groups", 0, func(ctx context.Context, l *Lab, args []string) (any, error) {
		err := l.rollback(ctx)
		return l.Active, err
	})
	add("retest GROUP APPROVED_DIGEST CHANGE", "Activate a build, transfer this group and repeat its original failed command", 3, func(ctx context.Context, l *Lab, args []string) (any, error) {
		return nil, l.retest(ctx, args[0], args[1], args[2])
	})
	add("status", "Show this machine's current release and task group receipts", 0, func(_ context.Context, l *Lab, _ []string) (any, error) { return l.registry, nil })
	add("run GROUP DIRECTORY PROVIDER PROMPT", "Create an isolated group on the active version, or resume the same request", 4, func(ctx context.Context, l *Lab, args []string) (any, error) {
		return l.launch(ctx, args[0], args[1], args[2], args[3])
	})
	add("child GROUP PROVIDER PROMPT", "Start a child of the original task on its current owner", 3, func(ctx context.Context, l *Lab, args []string) (any, error) {
		return nil, l.child(ctx, args[0], args[1], args[2])
	})
	add("collect GROUP", "Deliver the pending child result exactly once", 1, func(ctx context.Context, l *Lab, args []string) (any, error) {
		return nil, l.deliverChild(ctx, args[0])
	})
	add("handoff GROUP prepare|adopt|commit|abort", "Move an idle group to the active release in recoverable steps", 2, func(ctx context.Context, l *Lab, args []string) (any, error) {
		return nil, l.transfer(ctx, args[0], args[1])
	})
	add("send GROUP MESSAGE_ID TEXT", "Send a follow-up to the original task using a stable message ID", 3, func(ctx context.Context, l *Lab, args []string) (any, error) {
		if args[1] == "" || args[2] == "" {
			return nil, errors.New("provide a message ID and text")
		}
		cl, err := l.route(ctx, args[0])
		if err != nil {
			return nil, err
		}
		defer cl.Close()
		a, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: l.Groups[args[0]].Session, ClientMessageID: "lab-follow-" + args[1], Text: args[2]})
		return a.ID, err
	})
	sub := add("check GROUP CASE CHANGE -- COMMAND [ARG...]", "Run an explicit verification and send the last 4 KiB of output to this task (three attempts maximum)", 4, func(ctx context.Context, l *Lab, args []string) (any, error) {
		return nil, l.check(ctx, args[0], args[1], args[2], args[3:])
	})
	sub.Args = cobra.MinimumNArgs(4)
	add("report GROUP", "Retry the saved check receipt without running its command again", 1, func(ctx context.Context, l *Lab, args []string) (any, error) { return nil, l.report(ctx, args[0]) })
	add("stop GROUP", "Stop an idle development daemon without removing its home", 1, func(ctx context.Context, l *Lab, args []string) (any, error) {
		return nil, l.stop(ctx, args[0])
	})
	add("open GROUP", "Launch this group's desktop and server with separate development storage", 1, func(ctx context.Context, l *Lab, args []string) (any, error) {
		name := args[0]
		cl, err := l.route(ctx, name)
		if err != nil {
			return nil, err
		}
		cl.Close()
		home := l.home(name)
		inst, ok, err := control.Find(home)
		if err != nil {
			return nil, err
		}
		if !ok || !inst.Healthy {
			return nil, errors.New("task owner unavailable")
		}
		id := l.Groups[name].Owner
		app := exec.Command(devrelease.Binary(l.Release(id), "kaji"))
		app.Env = append(l.env(home, id), "HOME="+home, "CFFIXED_USER_HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "config"), "KAJI_DAEMON_URL=ws://"+inst.ListenAddr+"/ws", "KAJI_LAB_SERVER="+inst.ServerID, "KAJI_LAB_SESSION="+l.Groups[name].Session)
		if err = app.Start(); err != nil {
			return nil, err
		}
		pid := app.Process.Pid
		if l.Desktops == nil {
			l.Desktops = map[int]string{}
		}
		for old := range l.Desktops {
			if !control.ProcessAlive(old) {
				delete(l.Desktops, old)
			}
		}
		l.Desktops[pid] = id
		return fmt.Sprintf("desktop %d", pid), errors.Join(l.save(), app.Process.Release())
	})
	return cmd
}
