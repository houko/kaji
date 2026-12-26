//go:build !js && !ios && !android

package gc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

// tempNames are the temporary files and directories that one operation makes and removes again, so an old one was left by a process that was killed. Names whose files a running session, a worker or a user may still need are left out on purpose: kaji-mcp-, kaji-picture-, kaji-agent-, kaji-cluster-, kaji-demo- and kaji-prompt-.
var tempNames = regexp.MustCompile(`^(go-build\d+|kaji-(snapshot|photo|check|start|playtest|release-test|swarm)-.+|kaji-task-.+\.patch|kaji-stt-\d+\.wav)$`)

// storeTempNames are the leftovers of installing a daemon version, in the directory that holds the versions.
var storeTempNames = regexp.MustCompile(`^\.(trial|package|source)-.+$`)

// partialNames are downloads of a daemon version that did not finish.
var partialNames = regexp.MustCompile(`^download-.+$`)

// TempPlace is a directory with names in it that may go.
type TempPlace struct {
	Dir   string
	Names *regexp.Regexp
}

// TempPlaces lists where temporary files are left: the temporary directories of this user, and builds, the directory with the daemon versions.
func TempPlaces(builds string) []TempPlace {
	dirs := []string{os.TempDir()}
	if dir := os.Getenv("GOTMPDIR"); filepath.IsAbs(dir) && !slices.Contains(dirs, filepath.Clean(dir)) {
		dirs = append(dirs, filepath.Clean(dir))
	}
	var places []TempPlace
	for _, dir := range dirs {
		places = append(places, TempPlace{dir, tempNames})
	}
	places = append(places, TempPlace{builds, storeTempNames})
	downloads, _ := filepath.Glob(filepath.Join(builds, "downloads", "*"))
	for _, dir := range downloads {
		places = append(places, TempPlace{dir, partialNames})
	}
	return places
}

// TempItem is a temporary file or directory that went, or would go.
type TempItem struct {
	Path  string
	Bytes int64
}

// PruneTemp removes what is in places when nothing in it changed for age and no program runs from it. inUse returns the executables that run from a directory.
func PruneTemp(ctx context.Context, places []TempPlace, age time.Duration, now time.Time, inUse func(dir string) ([]fs.FileInfo, error), dryRun bool) ([]TempItem, error) {
	var items []TempItem
	var errs []error
	for _, place := range places {
		entries, err := os.ReadDir(place.Dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		var running []fs.FileInfo
		asked := false
		for _, e := range entries {
			if !place.Names.MatchString(e.Name()) || !e.IsDir() && !e.Type().IsRegular() {
				continue
			}
			info, err := e.Info()
			if err != nil || now.Sub(info.ModTime()) < age {
				continue
			}
			if !asked {
				asked = true
				if running, err = inUse(place.Dir); err != nil {
					errs = append(errs, err)
					break
				}
			}
			path := filepath.Join(place.Dir, e.Name())
			size, newest, err := usage(ctx, path, running)
			// What cannot be read completely is another user's, or in use.
			if err != nil || now.Sub(newest) < age {
				continue
			}
			if !dryRun {
				if err := os.RemoveAll(path); err != nil {
					if !errors.Is(err, fs.ErrPermission) {
						errs = append(errs, err)
					}
					continue
				}
			}
			items = append(items, TempItem{path, size})
		}
	}
	return items, errors.Join(append(errs, ctx.Err())...)
}

var errInUse = errors.New("a program runs from here")

// usage returns the size of path with everything in it and when something there last changed. It fails when one of running is in it.
func usage(ctx context.Context, path string, running []fs.FileInfo) (size int64, newest time.Time, err error) {
	err = filepath.WalkDir(path, func(_ string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if t := info.ModTime(); t.After(newest) {
			newest = t
		}
		if info.Mode().IsRegular() {
			size += onDisk(info.Size())
			for _, r := range running {
				if os.SameFile(info, r) {
					return errInUse
				}
			}
		}
		return nil
	})
	return size, newest, err
}
