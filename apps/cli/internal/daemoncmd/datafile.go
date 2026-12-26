//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/datafile"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/term"
)

func newDaemonExportCmd() *cobra.Command {
	var passwordFile string
	cmd := &cobra.Command{
		Use:   "export <file>",
		Short: "Write all of the daemon's data to one encrypted file, for another computer or for safekeeping",
		Long:  "Write the projects, sessions, conversations, schedules, bots, settings and saved keys to one file. It is always encrypted with a password you choose, because it holds your keys: without the password nobody can open it, and it cannot be recovered. The daemon may be running.\n\nWhat belongs to this computer is not in it: the daemon's identity and password, paired devices, connected computers, plugins and the files of your projects. Skills are not in it either; they are in folders other agents use too.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := OpenLocalConfig("daemon export")
			if err != nil {
				return err
			}
			if _, err := os.Lstat(args[0]); err == nil {
				return fmt.Errorf("%s exists already", args[0])
			}
			password, err := dataFilePassword(passwordFile, true)
			if err != nil {
				return err
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			// The first Ctrl+C lets the export clean up, the second ends it at once.
			context.AfterFunc(ctx, stop)
			// The name appears only once the file is complete.
			tmp, err := os.CreateTemp(filepath.Dir(args[0]), ".kaji-export-*")
			if err != nil {
				return err
			}
			defer os.Remove(tmp.Name())
			manifest, err := datafile.Export(ctx, tmp, mgr, server.Version, password)
			if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
				return err
			}
			if err := os.Rename(tmp.Name(), args[0]); err != nil {
				return err
			}
			info, err := os.Stat(args[0])
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(map[string]any{"file": args[0], "size": info.Size(), "manifest": manifest}, func() {
				fmt.Printf("Wrote %s (%s).\nKeep the password: the file cannot be opened without it.\n", args[0], protocol.FormatBytes(uint64(info.Size())))
			})
			return nil
		},
	}
	registerPasswordFile(cmd, &passwordFile)
	return cmd
}

func newDaemonImportCmd() *cobra.Command {
	var passwordFile string
	var yes, goOn, undo bool
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Replace the daemon's data with a file of kaji daemon export; the daemon has to be stopped",
		Long:  "Replace the projects, sessions, conversations, schedules, bots, settings and saved keys of this daemon with those in the file. The file is checked before anything changes, and the replaced data is kept, so that kaji daemon import --undo brings it back. The daemon's identity and password, paired devices, connected computers and plugins of this computer stay as they are.\n\nWhen the file comes from another computer, schedules, bots, boards, goals and workflows are stopped and waiting messages left out, so that nothing runs twice. Pass --moved when that computer no longer runs Kaji, and they go on here.\n\nStop the daemon first with kaji daemon stop.",
		Args: func(cmd *cobra.Command, args []string) error {
			if undo {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := OpenLocalConfig("daemon import")
			if err != nil {
				return err
			}
			// Held until the end, so no daemon starts on half replaced data.
			lock, err := mgr.AcquireLock()
			if errors.Is(err, config.ErrDaemonRunning) {
				return fmt.Errorf("%w; stop it first with kaji daemon stop", err)
			}
			if err != nil {
				return err
			}
			defer lock.Release()
			if undo {
				return undoImport(mgr, yes)
			}
			in, err := os.Open(args[0])
			if err != nil {
				return err
			}
			defer in.Close()
			password, err := dataFilePassword(passwordFile, false)
			if err != nil {
				return err
			}
			// From here on Ctrl+C must not leave the unpacked keys behind, nor half replaced data.
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			file, err := datafile.Open(ctx, in, mgr.HomeDir(), server.Version, password)
			if err != nil {
				return err
			}
			defer file.Close()
			m := file.Manifest
			if !yes && !confirmUntil(ctx, fmt.Sprintf("Replace the data in %s with the file made on %s by Kaji %s?", mgr.HomeDir(), m.MadeAt.Local().Format("2006-01-02 15:04"), m.Version)) {
				return errors.New("import canceled (pass --yes to skip the question)")
			}
			res, err := file.Apply(mgr, goOn)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() {
				fmt.Println("Imported.")
				if res.Stopped != nil {
					if text := stoppedText(*res.Stopped); text != "" {
						fmt.Printf("So that nothing runs on two computers: %s.\n", text)
					}
				}
				if len(res.MissingProjects) > 0 {
					fmt.Printf("This computer does not have the folders of these projects:\n  %s\n", strings.Join(res.MissingProjects, "\n  "))
				}
				fmt.Printf("The replaced data is kept in %s; kaji daemon import --undo brings it back.\n", res.Kept)
			})
			return nil
		},
	}
	registerPasswordFile(cmd, &passwordFile)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Import without asking for confirmation")
	cmd.Flags().BoolVar(&goOn, "moved", false, "The other computer no longer runs Kaji: schedules, bots and waiting messages go on here")
	cmd.Flags().BoolVar(&undo, "undo", false, "Bring back the data that the last import replaced")
	cmd.MarkFlagsMutuallyExclusive("undo", "moved")
	cmd.MarkFlagsMutuallyExclusive("undo", "password-file")
	return cmd
}

// confirmUntil asks like cmdutil.Confirm and takes the end of ctx for a no.
func confirmUntil(ctx context.Context, prompt string) bool {
	answer := make(chan bool, 1)
	go func() { answer <- cmdutil.Confirm(prompt) }()
	select {
	case yes := <-answer:
		return yes
	case <-ctx.Done():
		return false
	}
}

func undoImport(mgr *config.Manager, yes bool) error {
	if !yes && !cmdutil.Confirm(fmt.Sprintf("Bring back the data in %s from before the last import?", mgr.HomeDir())) {
		return errors.New("canceled (pass --yes to skip the question)")
	}
	kept, err := datafile.Undo(mgr.HomeDir())
	if err != nil {
		return err
	}
	cmdutil.PrintOutput(map[string]string{"status": "undone", "kept": kept}, func() {
		fmt.Printf("The data from before the last import is back. The imported data is kept in %s.\n", kept)
	})
	return nil
}

func stoppedText(s store.Stopped) string {
	var parts []string
	for _, p := range []struct {
		n         int64
		one, many string
	}{
		{s.Schedules, "1 schedule is paused", "%d schedules are paused"},
		{s.Bots, "1 bot is paused", "%d bots are paused"},
		{s.Boards, "1 board no longer starts its cards", "%d boards no longer start their cards"},
		{s.Goals, "1 goal is paused", "%d goals are paused"},
		{s.WorkflowRuns, "1 workflow run is canceled", "%d workflow runs are canceled"},
		{s.Messages, "1 waiting message is left out", "%d waiting messages are left out"},
	} {
		switch {
		case p.n == 1:
			parts = append(parts, p.one)
		case p.n > 1:
			parts = append(parts, fmt.Sprintf(p.many, p.n))
		}
	}
	return strings.Join(parts, ", ")
}

func registerPasswordFile(cmd *cobra.Command, file *string) {
	cmdutil.NamedVar(cmd.Flags(), file, "password-file", "File whose first line is the password, - for standard input, instead of asking")
}

// dataFilePassword asks for the password without showing it, twice for a new one, or reads it from file.
func dataFilePassword(file string, fresh bool) (string, error) {
	if file != "" {
		in := os.Stdin
		if file != "-" {
			f, err := os.Open(file)
			if err != nil {
				return "", err
			}
			defer f.Close()
			in = f
		}
		b, err := io.ReadAll(io.LimitReader(in, 64<<10))
		if err != nil {
			return "", err
		}
		line, _, _ := strings.Cut(string(b), "\n")
		if line = strings.TrimSuffix(line, "\r"); line == "" {
			return "", errors.New("the password is empty")
		}
		return line, nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("pass the password with --password-file")
	}
	ask := func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	password, err := ask("Password: ")
	if err != nil || !fresh {
		return password, err
	}
	if len(password) < datafile.MinPassword {
		return "", fmt.Errorf("the password needs at least %d characters", datafile.MinPassword)
	}
	again, err := ask("Again: ")
	if err == nil && again != password {
		err = errors.New("the passwords differ")
	}
	return password, err
}
