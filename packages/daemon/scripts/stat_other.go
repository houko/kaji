//go:build !unix && !js

package scripts

import "os"

type fileSig struct {
	exists  bool
	size    int64
	modNano int64
	ino     uint64
}

func statFileSig(path string) fileSig {
	info, err := os.Stat(path)
	if err != nil {
		return fileSig{}
	}
	return fileSig{
		exists:  true,
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}
