//go:build !unix

package sshtunnel

import "os"

func statSnapshot(p string) watchedStat {
	fi, err := os.Stat(p)
	if err != nil {
		return watchedStat{path: p, exists: false}
	}
	return watchedStat{
		path:    p,
		exists:  true,
		modNano: fi.ModTime().UnixNano(),
		size:    fi.Size(),
	}
}
