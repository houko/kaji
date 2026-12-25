//go:build !js

package toolcmd

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSpeechTranscribeCmd() *cobra.Command {
	req := protocol.SpeechTranscribeRequest{}
	cmd := &cobra.Command{
		Use:   "transcribe <file.wav|file.webm>",
		Short: "Transcribe a recording in one request, as the composer's microphone does",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch strings.ToLower(filepath.Ext(args[0])) {
			case ".wav":
				req.MimeType = "audio/wav"
			case ".webm":
				req.MimeType = "audio/webm"
			default:
				return fmt.Errorf("%s is neither a .wav nor a .webm file", args[0])
			}
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			if len(data) == 0 {
				return fmt.Errorf("%s is empty", args[0])
			}
			req.AudioBase64 = base64.StdEncoding.EncodeToString(data)
			return cmdutil.WithClient(2*time.Minute, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.SpeechTranscribe(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() { fmt.Println(res.Text) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&req.Language, "language", "", "Spoken language (BCP 47), empty for the configured default")
	cmd.Flags().StringVar(&req.Site, "site", protocol.SpeechSiteDictation, "Speech site: dictation or voiceMode")
	return cmd
}

// saveSpeech writes synthesized audio to a file.
func saveSpeech(res protocol.SpeechSynthesizeResponse, path string) error {
	if res.AudioBase64 == "" {
		return errors.New("the speech provider returned no audio to save; it speaks on the daemon's host")
	}
	audio, err := base64.StdEncoding.DecodeString(res.AudioBase64)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, audio, 0o644); err != nil {
		return err
	}
	out := map[string]any{"path": path, "mimeType": res.MimeType, "provider": res.Provider, "bytes": len(audio)}
	cmdutil.PrintOutput(out, func() { fmt.Printf("Saved %s (%s, %d bytes) from %s\n", path, res.MimeType, len(audio), res.Provider) })
	return nil
}
