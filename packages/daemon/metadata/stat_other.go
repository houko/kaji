//go:build !unix && !js

package metadata

import (
	"io/fs"
	"os"
)

type projectFileSig struct {
	exists  bool
	isDir   bool
	mode    fs.FileMode
	size    int64
	modNano int64
}

func statProjectFile(path string) projectFileSig {
	info, err := os.Stat(path)
	if err != nil {
		return projectFileSig{}
	}
	return projectFileSig{
		exists:  true,
		isDir:   info.IsDir(),
		mode:    info.Mode(),
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}
