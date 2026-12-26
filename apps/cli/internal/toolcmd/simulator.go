//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// simulatorTimeout is a little longer than the daemon waits for a simulator.
	simulatorTimeout = 5 * time.Minute
	simulatorCheck   = time.Second
)

// NewSimulatorCmd starts and shuts down the simulators and emulators of the daemon's computer.
func NewSimulatorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "simulator",
		Short: "Start and shut down iOS simulators and Android emulators",
		Long:  "Start and shut down the iOS simulators and Android emulators installed on the daemon's computer. A running one is a display of its remote desktop, which has to be turned on.",
	}
	var foreign bool
	stop := newSimulatorSetCmd("stop <simulator>", "Shut a simulator down", false, &foreign)
	stop.Flags().BoolVar(&foreign, "foreign", false, "Also shut down one that Kaji did not start and that something else may be using")
	cmd.AddCommand(&cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List the installed simulators",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := listSimulators(ctx, cl)
				if err != nil {
					return err
				}
				ids := make([]string, len(list))
				for i, sim := range list {
					ids[i] = sim.ID
				}
				cmdutil.PrintOutputIDs(list, ids, func() { printSimulators(list) })
				return nil
			})
		},
	}, newSimulatorSetCmd("start <simulator>", "Start a simulator and wait until it runs", true, new(bool)), stop)
	return cmd
}

func newSimulatorSetCmd(use, short string, on bool, foreign *bool) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Long:  short + ". It is named by its ID or, when no other has it, by its name.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(simulatorTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := listSimulators(ctx, cl)
				if err != nil {
					return err
				}
				sim, err := findSimulator(list, args[0])
				if err != nil {
					return err
				}
				if !on && sim.State == protocol.RemoteSimulatorOn && !sim.Started && !*foreign {
					return fmt.Errorf("%s was not started by Kaji and may be in use; add --foreign to shut it down", sim.Name)
				}
				list, err = cl.SetRemoteSimulator(ctx, protocol.RemoteSimulatorSetRequest{ID: sim.ID, On: on, Foreign: *foreign})
				if err != nil {
					return err
				}
				if sim, err = waitForSimulator(ctx, cl, list, sim, on); err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(sim, []string{sim.ID}, func() { fmt.Printf("%s is %s\n", sim.Name, sim.State) })
				return nil
			})
		},
	}
}

func listSimulators(ctx context.Context, cl *client.Client) ([]protocol.RemoteSimulator, error) {
	if !cl.ServerInfo().Features.RemoteSimulators {
		return nil, errors.New("this daemon is too old to start simulators; update it first")
	}
	return cl.RemoteSimulators(ctx)
}

func findSimulator(list []protocol.RemoteSimulator, given string) (protocol.RemoteSimulator, error) {
	var named []protocol.RemoteSimulator
	for _, sim := range list {
		if sim.ID == given {
			return sim, nil
		}
		if strings.EqualFold(sim.Name, given) {
			named = append(named, sim)
		}
	}
	switch len(named) {
	case 0:
		return protocol.RemoteSimulator{}, fmt.Errorf("no simulator %q; see kaji simulator ls", given)
	case 1:
		return named[0], nil
	}
	return protocol.RemoteSimulator{}, fmt.Errorf("%d simulators are called %q; give the ID from kaji simulator ls", len(named), given)
}

// waitForSimulator asks for the list until sim is on or off, as wanted.
func waitForSimulator(ctx context.Context, cl *client.Client, list []protocol.RemoteSimulator, sim protocol.RemoteSimulator, on bool) (protocol.RemoteSimulator, error) {
	want := protocol.RemoteSimulatorOff
	if on {
		want = protocol.RemoteSimulatorOn
	}
	for {
		now, err := findSimulator(list, sim.ID)
		switch {
		case err != nil:
			return sim, err
		case now.State == want:
			return now, nil
		case now.State != protocol.RemoteSimulatorStarting && now.State != protocol.RemoteSimulatorStopping:
			if now.Failed != "" {
				return now, fmt.Errorf("%s: %s", now.Name, now.Failed)
			}
			return now, fmt.Errorf("%s is %s", now.Name, now.State)
		}
		select {
		case <-ctx.Done():
			return now, fmt.Errorf("%s is still %s", now.Name, now.State)
		case <-time.After(simulatorCheck):
		}
		if list, err = cl.RemoteSimulators(ctx); err != nil {
			return now, err
		}
	}
}

func printSimulators(list []protocol.RemoteSimulator) {
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if !cmdutil.FlagNoHeaders {
		fmt.Fprintln(tw, "ID\tNAME\tSYSTEM\tSTATE")
	}
	for _, sim := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", sim.ID, sim.Name, sim.System, sim.State)
	}
	_ = tw.Flush()
}
