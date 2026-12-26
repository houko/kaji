//go:build darwin && !ios

package uicmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client/uilink"
)

// The window server takes well over ten seconds on a busy computer.
const captureTimeout = 45 * time.Second

func (a *api) screenshot(w window, path string) error {
	if !strings.EqualFold(filepath.Ext(path), ".png") {
		return errors.New("choose a .png output file")
	}
	ctx, cancel := context.WithTimeout(context.Background(), captureTimeout)
	defer cancel()
	data, err := appPicture(ctx, w)
	if err != nil && a.captureAllowed() {
		data, err = systemPicture(ctx, w)
	}
	switch {
	case errors.Is(err, uilink.ErrNoLink):
		return errOldApp
	case ctx.Err() != nil:
		return fmt.Errorf("Kaji window %d was not captured within %s; the computer may be busy, try again", w.Window, captureTimeout)
	case err != nil:
		return fmt.Errorf("cannot capture Kaji window %d: %w", w.Window, err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if err := writeNew(path, data); err != nil {
		return fmt.Errorf("save screenshot to a new file: %w", err)
	}
	scale := float64(cfg.Width) / w.Bounds.Width
	cmdutil.PrintOutput(map[string]any{"file": path, "width": cfg.Width, "height": cfg.Height, "scale": scale, "window": w.Window}, func() {
		fmt.Printf("%s (%d x %d pixels, %.2fx)\n", path, cfg.Width, cfg.Height, scale)
	})
	return nil
}

// systemPicture has macOS capture the window of an app that cannot do it itself, which takes the Screen Recording permission of the terminal.
func systemPicture(ctx context.Context, w window) ([]byte, error) {
	dir, err := os.MkdirTemp("", "kaji-capture-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "window.png")
	// screencapture occasionally succeeds without writing a file while the window redraws.
	for range 2 {
		if err := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-o", "-l", strconv.Itoa(w.Window), "-t", "png", tmp).Run(); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(tmp)
		if !errors.Is(err, os.ErrNotExist) {
			return data, err
		}
	}
	return nil, errors.New("macOS returned no image")
}

// writeNew writes a file that must not exist yet, readable by the user alone.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}
