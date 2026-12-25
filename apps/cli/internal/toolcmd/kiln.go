//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// kilnJobTimeout is a little above the five minutes the daemon gives one build or movie.
const kilnJobTimeout = 5*time.Minute + 15*time.Second

// NewKilnCmd builds 3D models with Kiln on the daemon host, like the 3D workshop of the Studio screen.
func NewKilnCmd() *cobra.Command {
	root := &cobra.Command{Use: "kiln", Short: "Build, download and film 3D models on the daemon host"}
	status := &cobra.Command{
		Use:   "status",
		Short: "Show whether Kiln and the movie renderer are installed",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := needKiln(cl); err != nil {
					return err
				}
				st, err := cl.KilnStatus(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(st, func() {
					fmt.Printf("Kiln:   %s\n", installed(st.KilnAvailable, st.KilnBinary))
					fmt.Printf("Movie:  %s\n", installed(st.StageAvailable, st.StageBinary))
				})
				return nil
			})
		},
	}

	var template, modelOut, sheetOut string
	build := &cobra.Command{
		Use:     "build [source]",
		Short:   "Build a model from a template or a Kiln source file",
		Long:    "Build a model from a template or a Kiln source file on the daemon host, and check it. The result stays on the daemon host; --save and --sheet copy the model and its contact sheet here. Interrupting the command cancels the build.",
		Example: "  kaji kiln build --template arcade --save arcade.glb --sheet arcade.png\n  kaji kiln build robot.scene.yaml",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (template == "") == (len(args) == 0) {
				return errors.New("pass either a source file or --template")
			}
			req := protocol.KilnBuildRequest{JobID: "kiln-" + uuid.NewString()[:8], Template: template}
			if len(args) > 0 {
				source, err := daemonPath(args[0])
				if err != nil {
					return err
				}
				req.Source = source
			}
			return kilnJob(req.JobID, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.KilnBuild(ctx, req)
				if err != nil {
					return err
				}
				if sheetOut != "" {
					if err := os.WriteFile(sheetOut, res.SheetData, 0o644); err != nil {
						return err
					}
				}
				if modelOut != "" {
					if err := saveModel(ctx, cl, res.Model, modelOut); err != nil {
						return err
					}
				}
				res.SheetData = nil
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("Model:   %s\nSheet:   %s\n%d triangles, %d materials, %d draw calls\n", res.Model, res.Sheet, res.Asset.Triangles, res.Asset.Materials, res.Asset.DrawCalls)
				})
				return nil
			})
		},
	}
	build.Flags().StringVar(&template, "template", "", "Start from a template: arcade, character or scene")
	build.Flags().StringVar(&modelOut, "save", "", "Copy the GLB model to this local file")
	build.Flags().StringVar(&sheetOut, "sheet", "", "Copy the PNG contact sheet to this local file")

	save := &cobra.Command{
		Use:   "save <model> <file>",
		Short: "Copy a GLB model from the daemon host to a local file",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			model, err := daemonPath(args[0])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(kilnJobTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := needKiln(cl); err != nil {
					return err
				}
				if err := saveModel(ctx, cl, model, args[1]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"model": model, "file": args[1]}, func() { fmt.Println(args[1]) })
				return nil
			})
		},
	}

	var coverOut string
	movie := &cobra.Command{
		Use:   "movie <model>",
		Short: "Render a turntable MP4 of a model on the daemon host",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			model, err := daemonPath(args[0])
			if err != nil {
				return err
			}
			req := protocol.KilnExportMovieRequest{JobID: "stage-" + uuid.NewString()[:8], Dir: filepath.Dir(model), Model: model}
			return kilnJob(req.JobID, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.KilnExportMovie(ctx, req)
				if err != nil {
					return err
				}
				if coverOut != "" {
					if err := os.WriteFile(coverOut, res.Cover, 0o644); err != nil {
						return err
					}
				}
				res.Cover = nil
				cmdutil.PrintOutput(res, func() { fmt.Println(res.Path) })
				return nil
			})
		},
	}
	movie.Flags().StringVar(&coverOut, "cover", "", "Copy the PNG cover to this local file")
	root.AddCommand(status, build, save, movie)
	return root
}

func installed(ok bool, path string) string {
	if ok {
		return path
	}
	return "not installed"
}

func needKiln(cl *client.Client) error {
	if !cl.ServerInfo().Features.Kiln {
		return errors.New("this daemon does not support 3D models, update it")
	}
	return nil
}

// daemonPath makes a path absolute for the daemon. The working directory means nothing to a remote one.
func daemonPath(path string) (string, error) {
	host, err := cmdutil.RemoteHost()
	if err != nil || host != "" {
		return path, err
	}
	return filepath.Abs(path)
}

func saveModel(ctx context.Context, cl *client.Client, model, file string) error {
	data, err := cl.KilnReadModel(ctx, model)
	if err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o644)
}

// kilnJob runs one job, prints its progress to stderr and cancels it on the daemon when the command is interrupted.
func kilnJob(jobID string, run func(ctx context.Context, cl *client.Client) error) error {
	ctx, stop := cmdutil.SignalContext()
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, kilnJobTimeout)
	defer cancel()
	quiet := cmdutil.StructuredOutput() || cmdutil.FlagQuiet
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{OnKilnProgress: func(ev protocol.KilnProgressEvent) {
		if ev.JobID != jobID || quiet {
			return
		}
		if ev.Kind == "movie" {
			if ev.Percent%10 == 0 {
				fmt.Fprintf(os.Stderr, "%d%%\n", ev.Percent)
			}
		} else if ev.Stage != "" {
			fmt.Fprintln(os.Stderr, ev.Stage)
		}
	}})
	if err != nil {
		return err
	}
	defer cl.Close()
	if err := needKiln(cl); err != nil {
		return err
	}
	err = run(ctx, cl)
	if ctx.Err() != nil {
		op, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		if _, cancelErr := cl.KilnCancel(op, jobID); cancelErr != nil {
			return errors.Join(err, cancelErr)
		}
	}
	return err
}
