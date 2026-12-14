package server

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

// Compute once for the running executable, independently of the revision stamped by the packager.
var ExecutableSHA256 = sync.OnceValues(func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
})

func developmentDigest() string {
	if !strings.Contains(Version, "-dev.") {
		return ""
	}
	sum, _ := ExecutableSHA256()
	return sum
}
