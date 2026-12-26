//go:build !js

package providers

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// heifTimeout bounds how long the system takes to write a photo again.
const heifTimeout = 30 * time.Second

// heifBrands are the brands of the photos phones take: HEIC, and AVIF, which has the same container.
var heifBrands = []string{"heic", "heix", "heim", "heis", "mif1", "msf1", "avif", "avis"}

// isHEIF reports whether data starts as a HEIC or AVIF file does.
func isHEIF(data []byte) bool {
	return len(data) >= 12 && string(data[4:8]) == "ftyp" && slices.Contains(heifBrands, string(data[8:12]))
}

func namesHEIF(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".heic", ".heif", ".avif":
		return true
	}
	return false
}

// heifJPEG is a HEIC or AVIF photo as a JPEG, written by the decoder of this computer: macOS has one, and Linux with the tools of libheif. The daemon brings none of its own, as the video format inside is patented.
func heifJPEG(data []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "kaji-photo-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "photo.heic"), filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), heifTimeout)
	defer cancel()
	cmd, err := heifCommand(ctx, in, out)
	if err != nil {
		return nil, err
	}
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return os.ReadFile(out)
}

func heifCommand(ctx context.Context, in, out string) (*exec.Cmd, error) {
	if runtime.GOOS == "darwin" {
		return exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "jpeg", "-s", "formatOptions", "90", in, "--out", out), nil
	}
	// The tool got its second name in libheif 1.19.
	for _, name := range []string{"heif-dec", "heif-convert"} {
		if tool, err := exec.LookPath(name); err == nil {
			return exec.CommandContext(ctx, tool, "-q", "90", in, out), nil
		}
	}
	return nil, errors.New("this computer has no decoder for HEIC photos")
}
