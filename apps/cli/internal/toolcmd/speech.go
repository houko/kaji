//go:build !js

package toolcmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/speech"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewSpeechCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "speech", Short: "Inspect speech/voice providers and test TTS"}
	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show STT/TTS readiness",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			st, err := cl.SpeechStatus(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(st, func() {
				fmt.Printf("STT: %s (ready=%v) · TTS: %s (ready=%v) · Voice: %s\n",
					st.STTProvider, st.STTReady, st.TTSProvider, st.TTSReady, st.Voice)
			})
			return nil
		},
	})
	var save string
	say := &cobra.Command{
		Use:   "say <text>",
		Short: "Synthesize speech via configured TTS provider",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.SpeechSynthesize(ctx, protocol.SpeechSynthesizeRequest{Text: strings.Join(args, " ")})
			if err != nil {
				return err
			}
			if save != "" {
				return saveSpeech(res, save)
			}
			cmdutil.PrintOutput(res, func() { fmt.Printf("Synthesized via %s (local=%v)\n", res.Provider, res.SpokenLocal) })
			return nil
		},
	}
	say.Flags().StringVar(&save, "save", "", "Write the audio to this file (not for a provider that speaks on the daemon's host)")
	cmd.AddCommand(say)
	cmd.AddCommand(newSpeechModelsCmd(), newSpeechDictateCmd(), newSpeechTranscribeCmd())
	return cmd
}

// newSpeechModelsCmd manages the daemon's local speech model library.
func newSpeechModelsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "models", Short: "List, download, and delete local speech models"}
	withClient := func(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
		if err != nil {
			return err
		}
		defer cl.Close()
		return fn(ctx, cl)
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List local speech models and their install state",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				models, err := cl.ListLocalSpeechModels(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(models, func() {
					for _, m := range models {
						state := m.Status
						if m.Status == "downloading" && m.TotalBytes > 0 {
							state = fmt.Sprintf("downloading %d%%", m.ReceivedBytes*100/m.TotalBytes)
						}
						flags := ""
						if m.IsDefault {
							flags += " default"
						}
						if m.InUse {
							flags += " in-use"
						}
						fmt.Printf("%-28s %-16s %6d MB%s\n", m.ID, state, m.DownloadSizeBytes/1_000_000, flags)
					}
				})
				return nil
			})
		},
	})
	var wait bool
	download := &cobra.Command{
		Use:   "download <model-id>",
		Short: "Download a local speech model",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(2*time.Hour, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DownloadLocalSpeechModel(ctx, args[0]); err != nil {
					return err
				}
				if !wait {
					cmdutil.PrintDone("downloading", args[0], "Downloading "+args[0])
					return nil
				}
				ticker := time.NewTicker(time.Second)
				defer ticker.Stop()
				for range ticker.C {
					models, err := cl.ListLocalSpeechModels(ctx)
					if err != nil {
						return err
					}
					for _, m := range models {
						if m.ID != args[0] {
							continue
						}
						switch m.Status {
						case "installed":
							cmdutil.PrintDone("installed", m.ID, "Installed "+m.ID)
							return nil
						case "failed":
							return fmt.Errorf("download %s failed: %s", m.ID, m.Error)
						case "downloading":
							if m.TotalBytes > 0 {
								fmt.Fprintf(os.Stderr, "\r%s %d%%", m.ID, m.ReceivedBytes*100/m.TotalBytes)
							}
						}
					}
				}
				return nil
			})
		},
	}
	download.Flags().BoolVar(&wait, "wait", false, "Wait until the download finishes")
	cmd.AddCommand(download)
	cmd.AddCommand(&cobra.Command{
		Use:   "rm <model-id>",
		Short: "Delete a downloaded local speech model",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DeleteLocalSpeechModel(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintDone("deleted", args[0], "Deleted "+args[0])
				return nil
			})
		},
	})
	return cmd
}

// newSpeechDictateCmd streams a 16-bit PCM WAV file through a daemon dictation session, printing partial transcripts to stderr and the final transcript to stdout.
func newSpeechDictateCmd() *cobra.Command {
	var language, site string
	cmd := &cobra.Command{
		Use:   "dictate <file.wav>",
		Short: "Transcribe a WAV file through streaming dictation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			samples, rate, err := speech.DecodeWAVPCM16(data)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			ds, err := cl.StartDictationStream(ctx, client.DictationStreamOptions{
				Format:   fmt.Sprintf("audio/pcm;rate=%d;bits=16", rate),
				Language: language,
				Site:     site,
				OnPartial: func(text string) {
					fmt.Fprintf(os.Stderr, "… %s\n", text)
				},
			})
			if err != nil {
				return err
			}
			chunk := rate / 10
			for off := 0; off < len(samples); off += chunk {
				end := min(off+chunk, len(samples))
				if err := ds.Send(ctx, samples[off:end]); err != nil {
					return err
				}
			}
			text, err := ds.Finish(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(protocol.SpeechTranscribeResponse{Text: text}, func() { fmt.Println(text) })
			return nil
		},
	}
	cmd.Flags().StringVar(&language, "language", "", "Spoken language (BCP 47), empty for the configured default")
	cmd.Flags().StringVar(&site, "site", protocol.SpeechSiteDictation, "Speech site: dictation or voiceMode")
	return cmd
}
