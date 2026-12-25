//go:build !js

package kiln

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var ErrStageMissing = errors.New("kaji-stage not installed")

func StageBinary() string {
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		matches, _ := filepath.Glob(filepath.Join(dir, "*.kaji-stage"))
		for _, name := range append(matches, filepath.Join(dir, "kaji-stage"), filepath.Join(dir, "kaji-stage.exe")) {
			if path, e := exec.LookPath(name); e == nil {
				return path
			}
		}
	}
	if path, err := exec.LookPath("kaji-stage"); err == nil {
		return path
	}
	return ""
}

type Movie struct {
	Path  string
	Cover []byte
}

func ExportMovie(ctx context.Context, bin string, r Result, progress func(int)) (Movie, error) {
	if err := ctx.Err(); err != nil {
		return Movie{}, err
	}
	if bin == "" {
		return Movie{}, ErrStageMissing
	}
	if !filepath.IsAbs(r.Dir) || !filepath.IsAbs(r.Model) || !strings.EqualFold(filepath.Ext(r.Model), ".glb") {
		return Movie{}, ErrInput
	}
	info, err := os.Stat(r.Model)
	if err != nil {
		return Movie{}, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > protocol.MaxKilnModelBytes {
		return Movie{}, ErrInput
	}
	dir, err := os.MkdirTemp(r.Dir, "Stage-")
	if err != nil {
		return Movie{}, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	cmd := exec.CommandContext(ctx, bin, r.Model)
	cmd.Dir = dir
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return Movie{}, err
	}
	if err = cmd.Start(); err != nil {
		return Movie{}, err
	}
	lines := bufio.NewScanner(pipe)
	for lines.Scan() {
		if pct, ok := parsePercentBytes(lines.Bytes()); ok {
			if progress != nil {
				progress(pct)
			}
		}
	}
	if lines.Err() != nil {
		pipe.Close()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return Movie{}, ctx.Err()
	}
	if err != nil {
		return Movie{}, fmt.Errorf("NSGo Stage (%w) %.350s", err, strings.TrimSpace(diagnostic.String()))
	}
	if lines.Err() != nil {
		return Movie{}, lines.Err()
	}
	path, err := output(dir, "turntable.mp4")
	if err != nil {
		return Movie{}, fmt.Errorf("NSGo Stage MP4: %w", err)
	}
	cover, err := output(dir, "cover.png")
	if err != nil {
		return Movie{}, err
	}
	data, err := os.ReadFile(cover)
	if err != nil {
		return Movie{}, err
	}
	keep = true
	return Movie{Path: path, Cover: data}, nil
}

func parsePercentBytes(b []byte) (int, bool) {
	if len(b) == 0 || len(b) > 3 {
		return 0, false
	}
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if n > 100 {
		return 0, false
	}
	return n, true
}
