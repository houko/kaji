//go:build !darwin && !linux && !js

package prompts

import "os"

func statSig(path string) fileSig {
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

func lstatSig(path string) fileSig {
	info, err := os.Lstat(path)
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
