//go:build !unix && !js

package bots

import (
	"os"
	"time"
)

type fileFingerprint struct {
	path   string
	exists bool
	info   os.FileInfo
}

func statFingerprint(path string) fileFingerprint {
	info, err := os.Stat(path)
	if err != nil {
		return fileFingerprint{path: path}
	}
	return fileFingerprint{path: path, exists: true, info: info}
}

func (fp fileFingerprint) valid() bool {
	info, err := os.Stat(fp.path)
	if err != nil {
		return !fp.exists
	}
	if !fp.exists {
		return false
	}
	return os.SameFile(fp.info, info) &&
		fp.info.Size() == info.Size() &&
		fp.info.ModTime().Equal(info.ModTime()) &&
		fp.info.IsDir() == info.IsDir()
}

func (fp fileFingerprint) isDirectory() bool     { return fp.exists && fp.info.IsDir() }
func (fp fileFingerprint) fileSize() int64       { return fp.info.Size() }
func (fp fileFingerprint) modTimeUTC() time.Time { return fp.info.ModTime().UTC() }
