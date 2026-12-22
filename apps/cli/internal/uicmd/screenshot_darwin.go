//go:build darwin && !ios

package uicmd

import (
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
)

// screencapture waits for the window server, which takes well over ten seconds on a busy computer.
const captureTimeout = 45 * time.Second

func (a *api) screenshot(w window, path string) error {
	if !a.captureAllowed() {
		return errors.New("grant Screen Recording access to the terminal running kaji in System Settings > Privacy & Security")
	}
	if !strings.EqualFold(filepath.Ext(path), ".png") {
		return errors.New("choose a .png output file")
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), ".kaji-capture-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "window.png")
	ctx, cancel := context.WithTimeout(context.Background(), captureTimeout)
	defer cancel()
	var f *os.File
	// screencapture occasionally succeeds without writing a file while the window redraws.
	for range 2 {
		if err := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-o", "-l", strconv.Itoa(w.Window), "-t", "png", tmp).Run(); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("macOS did not capture Kaji window %d within %s; the computer may be busy, try again", w.Window, captureTimeout)
			}
			return fmt.Errorf("cannot capture Kaji window %d: %w", w.Window, err)
		}
		if f, err = os.Open(tmp); !errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("macOS returned no image for window %d", w.Window)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		return err
	}
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if err := os.Link(tmp, path); err != nil {
		return fmt.Errorf("save screenshot to a new file: %w", err)
	}
	scale := float64(cfg.Width) / w.Bounds.Width
	cmdutil.PrintOutput(map[string]any{"file": path, "width": cfg.Width, "height": cfg.Height, "scale": scale, "window": w.Window}, func() {
		fmt.Printf("%s (%d x %d pixels, %.2fx)\n", path, cfg.Width, cfg.Height, scale)
	})
	return nil
}
