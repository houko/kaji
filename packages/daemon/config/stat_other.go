//go:build !js && !unix

package config

import "os"

func statFile(path string) fileSig {
	info, err := os.Stat(path)
	if err != nil {
		return fileSig{}
	}
	return fileSig{
		exists:  true,
		mode:    uint32(info.Mode()),
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}
